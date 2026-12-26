// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/config"
	"crychic/internal/netfault"
	"crychic/internal/netproxy"
)

// device is what a run of Crychic opens before any account: this device's
// settings.
type device struct {
	settings  *config.SettingsDB
	prefs     *config.PrefsStore
	overrides *config.OverridesWatcher
}

// openDevice opens the settings in dirs, with those settings.json sets
// applied.
func openDevice(dirs config.Dirs, log zerolog.Logger) (*device, error) {
	settings, err := config.OpenSettingsDB(dirs.Data)
	if err != nil {
		return nil, fmt.Errorf("open the settings: %w", err)
	}
	prefs, err := config.OpenPrefsStore(context.Background(), settings, dirs.Config, func(err error) {
		log.Warn().Err(err).Msg("Ignoring saved setting")
	})
	if err != nil {
		_ = settings.Close()
		return nil, fmt.Errorf("read the settings: %w", err)
	}
	prefs.SetErrorHandler(func(err error) {
		log.Warn().Err(err).Msg("Failed to save preferences")
	})
	overrides := config.NewOverridesWatcher(dirs.Config)
	logOverrides(log, overrides.Status())
	overrides.Subscribe(func(o config.Overrides) { prefs.SetOverrides(o.Device) })
	return &device{settings: settings, prefs: prefs, overrides: overrides}, nil
}

// useLogLevel applies the log level the settings name.
func (d *device) useLogLevel(diagnostic bool, log zerolog.Logger) {
	name := d.prefs.Get().LogLevel
	if name == "" {
		return
	}
	level, err := startLogLevel(name, diagnostic)
	if err != nil {
		log.Warn().Err(err).Msg("Ignoring invalid saved log level")
		return
	}
	zerolog.SetGlobalLevel(level)
}

// wrapDefaultTransport runs once, as each call would wrap the last one's.
var wrapDefaultTransport = sync.OnceFunc(netfault.WrapDefaultTransport)

// useProxy sends the process's requests through the proxy the settings name,
// whose password is in secrets.
func (d *device) useProxy(secrets core.Secrets, log zerolog.Logger) {
	proxy := d.prefs.Get().Proxy
	var password string
	if proxy.Mode == config.ProxyModeManual && proxy.CredentialID != "" {
		saved, _, err := secrets.Get(proxy.CredentialID)
		if err != nil {
			log.Warn().Err(err).Msg("Failed to read proxy password")
		} else {
			password = saved
		}
	}
	router := netproxy.NewRouter()
	router.Apply(proxy, password)
	netproxy.InstallDefault(router)
	wrapDefaultTransport()
}

// close saves what is unsaved and closes the settings.
func (d *device) close() error {
	if d == nil {
		return nil
	}
	d.prefs.Flush()
	return d.settings.Close()
}

// appSecrets is the part of the system's secure store that holds Crychic's
// secrets.
func appSecrets(s core.Secrets) core.Secrets {
	s.Service = "crychic.moe"
	return s
}

// launchLog is this launch's log file, which a window and a background run in
// one process share.
type launchLog struct {
	applog.File
	once       sync.Once
	unfinished []string
}

// open starts the log in dir, unless it runs already, and returns the
// segments of the last launch if that did not end cleanly.
func (l *launchLog) open(dir string, log zerolog.Logger) (unfinished []string) {
	l.once.Do(func() { l.unfinished = openLog(&l.File, dir, log) })
	return l.unfinished
}

func openLog(file *applog.File, dir string, log zerolog.Logger) (unfinished []string) {
	unfinished, err := applog.Unfinished(dir)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to read how the last launch ended")
	}
	if err := applog.Prune(dir); err != nil {
		log.Warn().Err(err).Str("dir", dir).Msg("Failed to remove old log files")
	}
	path, err := file.Open(dir, time.Now())
	if err != nil {
		log.Warn().Err(err).Str("dir", dir).Msg("Failed to open log file")
		return unfinished
	}
	log.Info().
		Str("path", path).
		Str("version", crychic.Version).
		Str("platform", runtime.GOOS+"/"+runtime.GOARCH).
		Msg("Logging to file")
	return unfinished
}
