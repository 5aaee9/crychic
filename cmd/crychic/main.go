// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/matrix"
	"crychic/internal/profiling"
	"crychic/internal/rtc"
	"crychic/internal/state"
	"crychic/internal/transcription"
	"crychic/internal/translation/offline"
	"crychic/internal/ui"
	"crychic/internal/uiprof"
	"crychic/internal/update"
)

func main() {
	logLevelFlag := flag.String("log-level", "", "log level: trace, debug, info, warn or error (or set CRYCHIC_LOG_LEVEL)")
	diagnosticFlag := flag.Bool(ui.DiagnosticFlag, false, "start in diagnostic mode: detailed logs and performance recording")
	flag.Parse()
	mobile := isMobileTarget
	diagnostic := *diagnosticFlag && !mobile

	// nsgo names the app's directories and its one-copy lock by its ID,
	// which only the nsgo tool and the Nix build set. Without one every
	// copy would run unlocked over a directory other apps share.
	if core.App().ID == "" {
		fmt.Fprintln(os.Stderr, "crychic: built without an app ID; build with nsgo or Nix")
		os.Exit(1)
	}

	levelOverride := cmp.Or(*logLevelFlag, os.Getenv("CRYCHIC_LOG_LEVEL"))
	level, levelErr := startLogLevel(levelOverride, diagnostic)
	zerolog.TimeFieldFormat = "2006-01-02T15:04:05.000Z07:00"
	logFile := &launchLog{}
	log := zerolog.New(zerolog.MultiLevelWriter(zerolog.ConsoleWriter{Out: os.Stderr}, logFile)).
		With().
		Timestamp().
		Logger()
	// The global level, not a per-logger one, so copies already handed to
	// subsystems follow runtime changes.
	zerolog.SetGlobalLevel(level)
	// Fall back to log when callers pass a context without a logger, so
	// hicli and mautrix zerolog.Ctx(ctx) diagnostics are not dropped.
	zerolog.DefaultContextLogger = &log
	zlog.Logger = log
	applog.RouteStdlib(log)
	rtc.SetLogger(log)
	if levelErr != nil {
		log.Warn().Err(levelErr).Msg("Ignoring invalid log level")
	}

	var (
		dirs        config.Dirs
		dev         *device
		prof        *uiprof.Recorder
		profileRec  *profiling.Recorder
		app         *ui.App
		accounts    *matrix.AccountManager
		stopSignals func()
		initErr     error
		startupWG   sync.WaitGroup
		stopStartup context.CancelFunc
	)

	var updates bool
	if !mobile {
		var err error
		updates, err = update.Configure()
		if err != nil {
			log.Error().Err(err).Msg("Failed to configure updates")
		}
	}

	openSettings := func(dirs config.Dirs) (*device, error) {
		d, err := openDevice(dirs, log)
		if err == nil && levelOverride == "" {
			d.useLogLevel(diagnostic, log)
		}
		return d, err
	}
	bg := &background{log: log, logs: logFile, open: openSettings}
	bg.handle()

	// Windows needs a composed window from creation to enable Mica later.
	var options []nsgo.Option
	if runtime.GOOS == "windows" {
		options = append(options, nsgo.WindowMaterial(desktop.WindowMaterialMica))
	}

	// nsgo.Run claims the app first (nsgo.yaml's single_instance: strict), so
	// a launch that hands off to the running copy, or quits beside it, never
	// reaches what follows, which opens the app's files.
	nsgo.Run(func(cx *core.Scope) {
		accountsFree := bg.takeOver()
		dirs = config.Dirs{Config: cx.ConfigDir(), Data: cx.DataDir(), Cache: cx.CacheDir(), Logs: cx.LogsDir()}
		if err := config.EnsureDirs(dirs); err != nil {
			initErr = fmt.Errorf("create the app's directories: %w", err)
			cx.Quit()
			return
		}

		if !mobile {
			stopSignals = quitOnSignal(cx, log)
		}

		unfinishedLogs := logFile.open(dirs.Logs, log)
		if err := config.ExcludeFromBackup(dirs); err != nil {
			log.Warn().Err(err).Msg("Failed to keep local data out of device backups")
		}

		blockOnDowngrade := func(err error) bool {
			info, ok := ui.DowngradeInfoFromError(err, crychic.Version)
			if !ok {
				return false
			}
			log.Error().Err(err).Msg("Refusing to start with an older Crychic build")
			nsgo.SetMainView(cx, ui.DowngradeBlockedView(info, cx.Quit))
			return true
		}

		var err error
		dev, err = openSettings(dirs)
		if err != nil {
			if blockOnDowngrade(err) {
				return
			}
			initErr = err
			cx.Quit()
			return
		}
		prefs := dev.prefs.Get()
		if !mobile {
			desktop.SetMainWindowFrame(cx, core.WindowFrame{
				X:      core.Points(prefs.WindowX),
				Y:      core.Points(prefs.WindowY),
				Move:   prefs.WindowPlaced,
				Width:  core.Points(prefs.WindowWidth),
				Height: core.Points(prefs.WindowHeight),
			})
			desktop.SetMainWindowMaximized(cx, prefs.WindowMaximized)
		}

		if diagnostic {
			log.Info().Msg("Starting in diagnostic mode")
			var pErr error
			prof, pErr = uiprof.Open(dirs.Cache)
			if pErr != nil {
				log.Warn().Err(pErr).Msg("Failed to open UI trace recorder")
			} else {
				log.Info().Str("path", prof.Path()).Msg("UI trace recording enabled")
			}
			profileRec, pErr = profiling.Start(profiling.Dir(dirs.Cache), profiling.AllKinds)
			if pErr != nil {
				log.Warn().Err(pErr).Msg("Failed to start profile recording")
			} else {
				log.Info().Msg("Profile recording started")
			}
		}

		if updates {
			update.SubscribeOnce(cx, dev.prefs)
		}

		secrets := appSecrets(cx.Secrets())
		dev.useProxy(secrets, log)

		store := state.NewStore()
		app = ui.NewApp(dirs, dev.prefs, store)
		app.SetOverrides(dev.overrides)
		app.SetProfiler(prof)
		if diagnostic {
			app.SetDiagnosticMode(profileRec)
		}
		if report := lastExitReport(cx, log, unfinishedLogs, mobile); shouldOfferExitReport(report, mobile) {
			app.SetExitReport(report)
		}

		app.SetProxySecrets(secrets)
		app.SetTranslationSecrets(secrets)
		offlineModelsDir := filepath.Join(dirs.Data, "translation-models")
		offlineRuntime := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: offlineModelsDir})
		offlineCatalog := offline.NewCatalog(offline.CatalogConfig{
			Root:     offlineModelsDir,
			OnChange: offlineRuntime.Reset,
		})
		cx.Cleanup(offlineRuntime.Close)
		app.SetOfflineTranslation(offlineCatalog, offlineRuntime)
		asrModelsDir := filepath.Join(dirs.Data, "asr-models")
		asrRuntime := transcription.NewRuntime(transcription.RuntimeConfig{})
		asrCatalog := transcription.NewCatalog(transcription.CatalogConfig{
			Root:     asrModelsDir,
			OnChange: asrRuntime.Reset,
		})
		cx.Cleanup(asrRuntime.Close)
		app.SetTranscription(asrCatalog, asrRuntime)
		startupCtx, cancelStartup := context.WithCancel(context.Background())
		stopStartup = cancelStartup
		startupWG.Go(func() { dev.overrides.Run(startupCtx, func(st config.OverridesStatus) { logOverrides(log, st) }) })
		cx.Cleanup(cancelStartup)
		initializing := false
		initialize := func() {
			if initializing || startupCtx.Err() != nil {
				return
			}
			initializing = true
			app.SetStartupMigration(custody.PendingStartupMigration(context.Background(), dev.settings))
			scansQRCodes := cx.Env().CanScanCode()
			startupWG.Go(func() {
				<-accountsFree
				mgr := matrix.NewAccountManager(dirs, dev.prefs, log, secrets)
				mgr.SetOverrides(dev.overrides)
				mgr.SetScansQRCodes(scansQRCodes)
				err := mgr.LoadLocal(startupCtx)
				var loginErr error
				if err == nil && mgr.AccountCount() == 0 {
					_, err = mgr.EnsureLoginSession(startupCtx)
					if errors.Is(err, custody.ErrDatabaseEncryptionUnavailable) {
						// The login page can resolve this one.
						err, loginErr = nil, err
					}
				}
				if startupCtx.Err() != nil {
					mgr.FlushAndStop()
					return
				}
				downgradeInfo, isDowngrade := ui.DowngradeInfoFromError(err, crychic.Version)
				if err != nil {
					mgr.FlushAndStop()
					if isDowngrade {
						log.Error().Err(err).Msg("Refusing to open local data from a newer Crychic build")
						cancelStartup()
					} else {
						log.Warn().Err(err).Msg("Failed to unlock local data")
					}
				}
				if err == nil {
					accounts = mgr
				}
				cx.Post(func() {
					initializing = false
					if err != nil {
						if isDowngrade {
							app.SetStartupDowngrade(downgradeInfo)
							return
						}
						app.SetStartupError()
						return
					}
					app.BindAccountManager(mgr)
					app.SetLoginSessionError(loginErr)
					app.SetStartupMigration("")
					app.SetStartupReady()
					app.NotifyStateChanged()
					prof.Record(uiprof.ActorUI, "startup.local_db_loaded", "", nil)
					mgr.Start(startupCtx)
					bg.share(mgr, app.OnPushFailed, app.OnPushRegistered)
				})
			})
		}
		app.SetStartupMigration(custody.PendingStartupMigration(context.Background(), dev.settings))
		app.SetStartupPending()
		app.SetStartupRetry(func() {
			app.SetStartupLoading()
			initialize()
		})
		nsgo.SetMainView(cx, app.Root)
		if !mobile {
			app.InstallTray(cx)
		}
		cx.Post(initialize)
	}, options...)

	if stopStartup != nil {
		stopStartup()
	}
	startupWG.Wait()
	if stopSignals != nil {
		stopSignals()
	}
	if initErr == nil && app != nil && !app.IsStartupDowngraded() {
		app.SnapshotActiveAnchor()
	}
	bg.share(nil, nil, nil)
	if accounts != nil {
		accounts.FlushAndStop()
	}
	<-bg.takeOver()
	if err := dev.close(); err != nil {
		log.Warn().Err(err).Msg("Failed to close the settings")
	}
	stopProfile := profileRec.Stop
	if app != nil {
		stopProfile = app.StopProfileRecording
	}
	if err := stopProfile(); err != nil {
		log.Warn().Err(err).Msg("Failed to save profile recording")
	} else if profileRec != nil {
		log.Info().Str("path", profiling.LatestDir(profiling.Dir(dirs.Cache))).Msg("Profile recording saved")
	}
	if prof != nil {
		counts, anomalies := prof.Summary()
		_ = prof.Close()
		log.Info().
			Str("path", prof.Path()).
			Interface("counts", counts).
			Interface("anomalies", anomalies).
			Msg("UI trace saved")
	}
	if initErr != nil {
		log.Error().Err(initErr).Msg("Failed to start Crychic")
	}
	_ = logFile.Close()
	if initErr != nil {
		os.Exit(1)
	}
}

// quitOnSignal asks nsgo to quit cleanly on termination signals so preferences,
// read positions, and the running marker flush before exit. A second signal
// restores the default handler so a hung shutdown can still be killed.
// startLogLevel parses name, "" meaning info. Diagnostic mode raises the
// level to at least debug. An invalid name yields info and the parse error.
func startLogLevel(name string, diagnostic bool) (zerolog.Level, error) {
	level, err := zerolog.ParseLevel(strings.ToLower(strings.TrimSpace(cmp.Or(name, "info"))))
	if err != nil {
		level = zerolog.InfoLevel
	}
	if diagnostic {
		level = min(level, zerolog.DebugLevel)
	}
	return level, err
}

func quitOnSignal(cx *core.Scope, log zerolog.Logger) func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		select {
		case sig := <-ch:
			signal.Stop(ch)
			log.Info().Stringer("signal", sig).Msg("Received termination signal, quitting")
			cx.Post(cx.Quit)
		case <-done:
		}
	}()
	return func() {
		signal.Stop(ch)
		close(done)
	}
}

// shouldOfferExitReport reports whether report should prompt the user about
// an unexpected exit. On mobile, OS background kills and task removals are
// normal and leave the running log marker behind, so only actual crash traces
// trigger the prompt (while still bundling any unfinished logs with them).
func shouldOfferExitReport(report applog.ExitReport, mobile bool) bool {
	if mobile {
		return len(report.Crashes) > 0
	}
	return len(report.Crashes) > 0 || len(report.Logs) > 0
}

// lastExitReport gathers what the last launch left when it crashed or was
// killed: its unfinished log, and the crash traces nsgo kept, which it
// acknowledges so the next launch does not offer them again. Development
// builds keep no traces.
func lastExitReport(cx *core.Scope, log zerolog.Logger, logs []string, mobile bool) applog.ExitReport {
	report := applog.ExitReport{Logs: logs}
	if !mobile && len(logs) > 0 {
		log.Warn().Strs("logs", logs).Msg("Last launch did not exit cleanly")
	}
	if core.App().Development {
		return report
	}
	crashes, err := cx.CrashReports()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to list crash reports")
	}
	for _, c := range crashes {
		text, err := readCrash(c)
		if err != nil {
			log.Warn().Err(err).Time("crash_time", c.Time).Msg("Failed to read crash report")
			continue
		}
		log.Warn().Time("crash_time", c.Time).Str("kind", c.Kind).Str("crash_version", c.Version).Msg("Last launch crashed")
		report.Crashes = append(report.Crashes, applog.Crash{Time: c.Time, Text: text})
		if err := c.Acknowledge(); err != nil {
			log.Warn().Err(err).Msg("Failed to remove crash report")
		}
	}
	return report
}

// maxCrashBytes bounds a trace kept in memory; a trace of every goroutine
// stays far below it.
const maxCrashBytes = 4 << 20

func readCrash(c core.CrashReport) ([]byte, error) {
	rc, err := c.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	header := fmt.Sprintf("Version: %s\nBuild: %s\nPlatform: %s\nKind: %s\nTime: %s\n\n",
		c.Version, c.Build, c.Platform, c.Kind, c.Time.Format(time.RFC3339))
	body, err := io.ReadAll(io.LimitReader(rc, maxCrashBytes))
	return append([]byte(header), body...), err
}

// logOverrides records what settings.json sets, so a settings file that does
// not apply can be told from one that does.
func logOverrides(log zerolog.Logger, st config.OverridesStatus) {
	switch {
	case st.Err != nil:
		log.Warn().Err(st.Err).Str("path", st.Path).Msg("Ignoring settings file that cannot be read")
	case st.Found:
		ev := log.Info()
		if len(st.Skipped) > 0 {
			ev = log.Warn().Errs("skipped", st.Skipped)
		}
		ev.Str("path", st.Path).Int("applied", st.Applied).Msg("Read settings file")
	}
}
