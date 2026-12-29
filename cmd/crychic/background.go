// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/matrix"
	"crychic/internal/ui"
)

// backgroundRunTime is the most a background run takes, for an account that
// has a lot to catch up on.
const backgroundRunTime = 3 * time.Minute

// errWindowOpening ends a run that finds a window opening the accounts.
var errWindowOpening = errors.New("a window is opening the accounts")

// background catches the accounts up while no window does, so that they go on
// notifying: the system starts the app for it, without a window, now and then
// (core.OnBackgroundRefresh) and as a push message comes (mobile.OnPush). Two
// clients of one account would overwrite each other's encryption state, so
// runs that open the accounts take turns, close them before a window that
// starts in their process opens them, and later runs use the window's.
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
	// pushFailed tells the window that the app chosen for push messages
	// refused.
	pushFailed func(mobile.PushFailure)
	// pushRegistered tells the window that an endpoint registration succeeded.
	pushRegistered func()
	// cancel ends the run that has the accounts open, and ended closes once it
	// has closed them. Both are nil without one.
	cancel context.CancelFunc
	ended  chan struct{}
}

// handle has the system's background runs come here. Call it before
// nsgo.Run.
func (b *background) handle() {
	core.OnBackgroundRefresh(b.refresh)
	mobile.OnPush(b.push)
}

// refresh is the app's background refresh.
func (b *background) refresh(r *core.BackgroundRefresh) error {
	since := time.Now()
	b.logRun(since, b.run(r, nil, true, func(ctx context.Context, accounts *matrix.AccountManager) error {
		return accounts.CatchUp(ctx, since)
	}))
	// Runs go on at their interval. Reporting a failure would have Android wait
	// longer after each one, up to hours while a server is down.
	return nil
}

// push hears from the app that receives this device's push messages. After an
// error the system gives r's events to a later run.
func (b *background) push(r *mobile.PushRun) error {
	since := time.Now()
	var named []string
	for _, e := range r.Events {
		if !slices.Contains(named, e.Instance) {
			named = append(named, e.Instance)
		}
	}
	err := b.run(r.BackgroundRefresh, named, false, func(ctx context.Context, accounts *matrix.AccountManager) error {
		return b.handlePush(ctx, accounts, r.Events, since)
	})
	b.logRun(since, err)
	if errors.Is(err, matrix.ErrNeedsWindow) || errors.Is(err, dbguard.ErrUpgradePending) {
		// The window catches up and registers for push messages anew.
		return nil
	}
	return err
}

func (b *background) handlePush(ctx context.Context, accounts *matrix.AccountManager, events []mobile.PushEvent, since time.Time) error {
	var errs []error
	targets := map[string][]matrix.PushTarget{}
	receipts := map[string]string{}
	for _, e := range events {
		s := accounts.Session(e.Instance)
		if s == nil {
			b.log.Debug().Str("kind", string(e.Kind)).Str("instance", e.Instance).Msg("Ignoring push event for unloaded account")
			continue
		}
		switch e.Kind {
		case mobile.PushMessage:
			target, receipt, ok := matrix.ParsePushMessage(e.Message)
			if !ok {
				continue
			}
			if receipt != "" {
				receipts[e.Instance] = receipt
			}
			if s.Service.CaughtUpWith(ctx, target) {
				continue
			}
			if s.Service.TryNotifyPushEvent(ctx, target) {
				continue
			}
			b.log.Debug().Str("account", s.ID).Stringer("room_id", target.RoomID).Stringer("event_id", target.EventID).Msg("Push message requires catch-up")
			targets[s.ID] = append(targets[s.ID], target)
		case mobile.PushRegistered:
			b.log.Info().Str("account", s.ID).Msg("Received push endpoint from distributor")
			if err := s.Service.SetPushEndpoint(ctx, e.Endpoint); err != nil {
				errs = append(errs, err)
				continue
			}
			b.mu.Lock()
			registered := b.pushRegistered
			b.mu.Unlock()
			if registered != nil {
				registered()
			}
		case mobile.PushUnregistered:
			b.log.Warn().Str("account", s.ID).Msg("Distributor unregistered push instance")
			errs = append(errs, s.Service.DropPushEndpoint(ctx))
		case mobile.PushFailed:
			b.log.Warn().Str("reason", string(e.Failure)).Msg("Push registration refused")
			// An endpoint from before no longer reaches this device.
			if err := s.Service.DropPushEndpoint(ctx); err != nil {
				errs = append(errs, err)
				continue
			}
			b.mu.Lock()
			failed := b.pushFailed
			b.mu.Unlock()
			if failed != nil {
				failed(e.Failure)
			}
		}
	}
	if len(targets) > 0 {
		accounts.Start(ctx)
		errs = append(errs, accounts.CatchUpForPush(ctx, since, targets))
	}
	// Finish notification work before spending background time on registration.
	for id, receipt := range receipts {
		if s := accounts.Session(id); s != nil {
			if err := s.Service.AcceptPushReceipt(ctx, receipt); err != nil {
				b.log.Warn().Msg("Failed to update push subscription receipt")
			}
		}
	}
	return errors.Join(errs...)
}

func (b *background) logRun(since time.Time, err error) {
	switch {
	case err == nil:
		b.log.Debug().Dur("took", time.Since(since)).Msg("Caught up in the background")
	case errors.Is(err, matrix.ErrNeedsWindow), errors.Is(err, dbguard.ErrUpgradePending):
		b.log.Info().Err(err).Msg("Not syncing in the background until the app is opened")
	case errors.Is(err, context.Canceled), errors.Is(err, errWindowOpening):
		b.log.Debug().Msg("Background run ended early")
	default:
		b.log.Warn().Err(err).Msg("Failed to catch up in the background")
	}
}

// run does work with the window's accounts, or without a window with those
// that show notifications, of those named in only if any are, which it opens
// once no other run has them and closes again.
func (b *background) run(r *core.BackgroundRefresh, only []string, startSync bool, work func(context.Context, *matrix.AccountManager) error) error {
	ctx, cancel := context.WithTimeout(r.Context(), backgroundRunTime)
	defer cancel()
	for {
		b.mu.Lock()
		if b.window {
			accounts := b.accounts
			b.mu.Unlock()
			if accounts == nil {
				return errWindowOpening
			}
			return work(ctx, accounts)
		}
		other := b.ended
		if other == nil {
			b.cancel, b.ended = cancel, make(chan struct{})
			b.mu.Unlock()
			defer b.finish()
			return b.withAccounts(ctx, r, only, startSync, work)
		}
		b.mu.Unlock()
		select {
		case <-other:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// finish lets others have the accounts.
func (b *background) finish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.ended)
	b.cancel, b.ended = nil, nil
}

// withAccounts opens the accounts and syncs them during work, shows what they
// notify of and closes them.
func (b *background) withAccounts(ctx context.Context, r *core.BackgroundRefresh, only []string, startSync bool, work func(context.Context, *matrix.AccountManager) error) (err error) {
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
	if err := accounts.LoadUnattended(ctx, only...); err != nil {
		return err
	}
	notifier := ui.NewBackgroundNotifier(accounts, dev.prefs.Get(), r.Notify, r.CloseNotification, b.log)
	accounts.SetNotificationHandler(notifier)
	if startSync {
		accounts.Start(ctx)
	}
	err = work(ctx, accounts)
	notifier.Wait()
	return err
}

// takeOver leaves the accounts to a window from now on. The channel it returns
// closes once no run has them open.
func (b *background) takeOver() <-chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.window = true
	if b.ended == nil {
		free := make(chan struct{})
		close(free)
		return free
	}
	b.cancel()
	return b.ended
}

// share has runs use the accounts the window opened, and tell it of push
// registration outcomes; nil ends that.
func (b *background) share(accounts *matrix.AccountManager, pushFailed func(mobile.PushFailure), pushRegistered func()) {
	b.mu.Lock()
	b.accounts, b.pushFailed, b.pushRegistered = accounts, pushFailed, pushRegistered
	b.mu.Unlock()
}
