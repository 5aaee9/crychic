// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/matrix"
	"crychic/internal/ui"
)

// backgroundRunTime is the most a background run takes, for an account that
// has a lot to catch up on.
const backgroundRunTime = 3 * time.Minute

// background catches the accounts up while no window does, so that they go on
// notifying: the system starts the app for it now and then, without a window
// (core.OnBackgroundRefresh). Two clients of one account would overwrite each
// other's encryption state, so a run closes the accounts before a window that
// starts in its process opens them, and later runs use the window's.
type background struct {
	log  zerolog.Logger
	logs *launchLog
	// open opens this device's settings.
	open func(config.Dirs) (*device, error)

	mu sync.Mutex
	// window is set once a window takes over, whose accounts are nil until it
	// has opened them.
	window   bool
	accounts *matrix.AccountManager
	// cancel ends the last run that opened the accounts itself, and ended
	// closes once it has closed them.
	cancel context.CancelFunc
	ended  chan struct{}
}

// refresh is the app's background refresh.
func (b *background) refresh(r *core.BackgroundRefresh) error {
	since := time.Now()
	ctx, cancel := context.WithTimeout(r.Context(), backgroundRunTime)
	defer cancel()
	err := b.run(ctx, cancel, r, since)
	switch {
	case err == nil:
		b.log.Debug().Dur("took", time.Since(since)).Msg("Caught up in the background")
	case errors.Is(err, matrix.ErrNeedsWindow), errors.Is(err, dbguard.ErrUpgradePending):
		b.log.Info().Err(err).Msg("Not syncing in the background until the app is opened")
	case errors.Is(err, context.Canceled):
		b.log.Debug().Msg("Background run ended early")
	default:
		b.log.Warn().Err(err).Msg("Failed to catch up in the background")
	}
	// Runs go on at their interval. Reporting a failure would have Android wait
	// longer after each one, up to hours while a server is down.
	return nil
}

func (b *background) run(ctx context.Context, cancel context.CancelFunc, r *core.BackgroundRefresh, since time.Time) error {
	b.mu.Lock()
	if b.window {
		accounts := b.accounts
		b.mu.Unlock()
		if accounts == nil {
			return nil
		}
		return accounts.CatchUp(ctx, since)
	}
	ended := make(chan struct{})
	b.cancel, b.ended = cancel, ended
	b.mu.Unlock()
	defer close(ended)
	return b.catchUp(ctx, r, since)
}

// catchUp opens the accounts, syncs them until they have what arrived before
// since, shows what they notify of and closes them.
func (b *background) catchUp(ctx context.Context, r *core.BackgroundRefresh, since time.Time) (err error) {
	app := core.AppDirs(core.App().ID)
	dirs := config.Dirs{Config: app.Config, Data: app.Data, Cache: app.Cache, Logs: app.Logs}
	b.logs.open(dirs.Logs, b.log)
	if err := config.CheckSettingsDBCurrent(ctx, dirs.Data); err != nil {
		return err
	}
	dev, err := b.open(dirs)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, dev.close()) }()
	secrets := appSecrets(r.Secrets())
	dev.useProxy(secrets, b.log)

	accounts := matrix.NewAccountManager(dirs, dev.prefs, b.log, secrets)
	defer accounts.FlushAndStop()
	accounts.SetOverrides(dev.overrides)
	if err := accounts.LoadUnattended(ctx); err != nil {
		return err
	}
	notifier := ui.NewBackgroundNotifier(accounts, dev.prefs.Get(), r.Notify, b.log)
	accounts.SetNotificationHandler(notifier)
	accounts.Start(ctx)
	err = accounts.CatchUp(ctx, since)
	notifier.Wait()
	return err
}

// takeOver leaves the accounts to a window from now on. The channel it returns
// closes once no run has them open.
func (b *background) takeOver() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.window = true
	if b.cancel == nil {
		free := make(chan struct{})
		close(free)
		return free
	}
	b.cancel()
	return b.ended
}

// share has runs use the accounts the window opened; nil ends that.
func (b *background) share(accounts *matrix.AccountManager) {
	b.mu.Lock()
	b.accounts = accounts
	b.mu.Unlock()
}
