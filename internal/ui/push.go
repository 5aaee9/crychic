// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/rs/zerolog/log"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
)

const (
	// pushAppsPage lists the apps that receive push messages for others.
	pushAppsPage = "https://unifiedpush.org/users/distributors/"
	// pushStopWait is how long the homeserver has to confirm that it stops
	// sending push messages.
	pushStopWait = 30 * time.Second
)

// pushRegistrations keeps the accounts registered with the app the user chose
// to receive their push messages.
type pushRegistrations struct {
	// refused is set after that app refused a registration. UI thread only.
	refused bool

	// mu guards wanted: the app each account is to be registered with, by the
	// account's ID, "" for none.
	mu     sync.Mutex
	wanted map[string]string
	// asking is held while accounts are registered and guards asked, the app
	// each was last registered with.
	asking sync.Mutex
	asked  map[string]string
}

func pushSupported(*core.Scope) bool { return mobile.PushSupported() }

// keepPushRegistered has the app the user chose receive the push messages of
// every account that shows notifications. It registers them anew with each
// start, as that app may have lost them, and as the user comes back to
// Crychic after a refusal.
func (a *App) keepPushRegistered(cx *core.Scope) {
	if !mobile.PushSupported() {
		return
	}
	away := false
	cx.Effect(func() {
		again := false
		switch cx.Env().Lifecycle() {
		case core.LifecycleBackground:
			away = true
		case core.LifecycleActive:
			again = away && a.push.refused
			away = false
		}
		_ = a.rev.Get()
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		_ = a.notifyPrefs.Get()
		chosen := a.prefs.Get().PushDistributor
		accounts := a.accounts
		if accounts == nil {
			return
		}
		wanted := map[string]string{}
		for _, s := range accounts.Sessions() {
			wanted[s.ID] = ""
			// Homeservers send guests no push messages.
			if s.Prefs.Get().Notifications.Enabled && !s.Service.IsGuest() {
				wanted[s.ID] = chosen
			}
		}
		a.push.mu.Lock()
		same := a.push.wanted != nil && maps.Equal(a.push.wanted, wanted)
		a.push.wanted = wanted
		a.push.mu.Unlock()
		if same && !again {
			return
		}
		if again {
			a.push.refused = false
		}
		// The system and the homeserver take their time to answer.
		go a.push.register(accounts, again)
	})
}

// register makes the registrations wanted, again those made before if again is
// set.
func (r *pushRegistrations) register(accounts *matrix.AccountManager, again bool) {
	r.asking.Lock()
	defer r.asking.Unlock()
	r.mu.Lock()
	wanted := r.wanted
	r.mu.Unlock()
	if r.asked == nil || again {
		r.asked = map[string]string{}
	}
	installed, err := mobile.PushDistributors()
	if err != nil {
		log.Warn().Err(err).Msg("Failed to list the apps that receive push messages")
		return
	}
	for account, app := range wanted {
		if app != "" && !slices.ContainsFunc(installed, func(d mobile.PushDistributor) bool { return d.ID == app }) {
			// A transient PackageManager query miss or stopped distributor must not
			// silently clear push.xml and drop the homeserver pusher.
			log.Warn().
				Str("account", account).
				Str("distributor", app).
				Int("installed", len(installed)).
				Msg("Chosen push distributor not found in installed list; keeping existing pusher")
			continue
		}
		if last, ok := r.asked[account]; ok && last == app {
			continue
		}
		if err := registerPush(accounts, account, app); err != nil {
			// Not recorded, so the next change tries again.
			log.Warn().Err(err).Str("account", account).Str("distributor", app).Msg("Failed to change where push messages go")
			continue
		}
		r.asked[account] = app
	}
	for account := range r.asked {
		if _, ok := wanted[account]; !ok {
			// Signing out had the homeserver stop.
			_ = mobile.UnregisterPush(account)
			delete(r.asked, account)
		}
	}
}

// registerPush has app receive account's push messages, or none for "".
func registerPush(accounts *matrix.AccountManager, account, app string) error {
	if app != "" {
		log.Info().Str("account", account).Str("distributor", app).Msg("Registering push notifications with distributor")
		// Without a description, app learns no more than that Crychic asks.
		return mobile.RegisterPush(app, account, "")
	}
	log.Debug().Str("account", account).Msg("Ensuring push notifications are unregistered")
	err := mobile.UnregisterPush(account)
	if s := accounts.Session(account); s != nil {
		ctx, cancel := context.WithTimeout(context.Background(), pushStopWait)
		defer cancel()
		err = errors.Join(err, s.Service.DropPushEndpoint(ctx))
	}
	return err
}

// OnPushFailed hears that the app chosen to receive push messages refused.
func (a *App) OnPushFailed(reason mobile.PushFailure) {
	log.Warn().Str("reason", string(reason)).Msg("Push distributor refused registration")
	a.postToRoot(func(cx *core.Scope) {
		switch reason {
		case mobile.PushFailureAction:
			a.push.refused = true
			a.showToast(locales.SettingsNotifPushAttention(cx))
			return
		case mobile.PushFailureVAPID:
			// It takes no messages from homeservers, now or later.
			a.savePrefs(func(p *config.Preferences) { p.PushDistributor = "" })
		default:
			a.push.refused = true
		}
		a.showToast(locales.SettingsNotifPushFailed(cx))
	})
}

// pushGroup lets the user choose the app that receives push messages, where
// Crychic takes any.
func (a *App) pushGroup(cx *core.Scope, disabled func() bool) core.Node {
	if !mobile.PushSupported() {
		return nil
	}
	installed := core.NewSignal[*[]mobile.PushDistributor](cx, nil)
	cx.Effect(func() {
		// The user may come back from installing one.
		if cx.Env().Lifecycle() != core.LifecycleActive {
			return
		}
		go func() {
			found, err := mobile.PushDistributors()
			if err != nil {
				log.Warn().Err(err).Msg("Failed to list the apps that receive push messages")
				return
			}
			cx.Post(func() {
				if last := installed.GetUntracked(); last == nil || !slices.Equal(*last, found) {
					installed.Set(&found)
				}
			})
		}()
	})
	return core.Show{
		When: func() bool { return installed.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				return withTestID(a.adwPreferencesGroupFunc(cx,
					func() string { return locales.SettingsNotifGroupPush(cx) },
					func() string { return locales.SettingsNotifGroupPushDesc(cx) },
					a.pushAppRow(cx, *installed.Get(), disabled)), "settings-push")
			})
		},
	}
}

func (a *App) pushAppRow(cx *core.Scope, installed []mobile.PushDistributor, disabled func() bool) core.Node {
	if len(installed) == 0 {
		return a.adwActionRowFunc(cx, func() string { return locales.SettingsNotifPushGet(cx) }, nil,
			a.adwExternalLinkIcon(), func() { cx.OpenURL(pushAppsPage, nil) })
	}
	// One that was removed since counts as off.
	chosen := func() (app mobile.PushDistributor) {
		id := a.prefs.Get().PushDistributor
		if i := slices.IndexFunc(installed, func(d mobile.PushDistributor) bool { return d.ID == id }); i >= 0 {
			app = installed[i]
		}
		return app
	}
	off := func() string { return locales.SettingsNotifPushOff(cx) }
	option := func(id string, label func() string) core.Node {
		return a.adwContextMenuRadioItemFunc(nil, label, func() bool { return chosen().ID == id }, func() {
			a.savePrefs(func(p *config.Preferences) { p.PushDistributor = id })
		})
	}
	items := []core.Node{option("", off)}
	for _, d := range installed {
		items = append(items, option(d.ID, func() string { return d.Name }))
	}
	return a.adwComboRowFunc(cx,
		func() string { return locales.SettingsNotifPushApp(cx) },
		func() string {
			if app := chosen(); app.ID != "" {
				return app.Name
			}
			return off()
		},
		disabled, "settings-push-app", items...)
}
