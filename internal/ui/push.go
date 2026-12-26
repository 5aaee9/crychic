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
	// refused and lastFailure are updated on the UI thread only.
	refused     bool
	lastFailure mobile.PushFailure

	// Signals observed by Settings UI and adaptive background refresh (UI thread).
	stateRev *core.Signal[int]
	active   *core.Signal[bool]
	regs     []mobile.PushRegistration

	// mu guards wanted: the app each account is to be registered with, by the
	// account's ID, "" for none.
	mu     sync.Mutex
	wanted map[string]string
	// asking is held while accounts are registered and guards asked, the app
	// each was last registered with.
	asking sync.Mutex
	asked  map[string]string
}

func (r *pushRegistrations) ensureSignals(cx *core.Scope) {
	if r.stateRev == nil {
		r.stateRev = core.NewSignal(cx, 0)
	}
	if r.active == nil {
		r.active = core.NewSignal(cx, false)
	}
}

func (r *pushRegistrations) bumpState() {
	if r.stateRev != nil {
		r.stateRev.Set(r.stateRev.GetUntracked() + 1)
	}
}

func (r *pushRegistrations) hasActiveFor(distributor string) bool {
	if distributor == "" {
		return false
	}
	return slices.ContainsFunc(r.regs, func(reg mobile.PushRegistration) bool {
		return reg.Distributor == distributor && reg.Active
	})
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
	a.push.ensureSignals(cx)
	away := false
	lastChosen := ""
	cx.Effect(func() {
		again := false
		resumed := false
		switch cx.Env().Lifecycle() {
		case core.LifecycleBackground:
			away = true
		case core.LifecycleActive:
			resumed = away
			again = away && a.push.refused
			away = false
		}
		_ = a.rev.Get()
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		_ = a.notifyPrefs.Get()
		chosen := a.prefs.Get().PushDistributor
		if chosen != lastChosen {
			lastChosen = chosen
			a.push.lastFailure = ""
			a.push.refused = false
			if a.push.active != nil {
				a.push.active.Set(a.push.hasActiveFor(chosen))
			}
			a.push.bumpState()
		}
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
			if resumed {
				a.refreshPushRegistrations()
			}
			return
		}
		if again {
			a.push.refused = false
			a.push.lastFailure = ""
			a.push.bumpState()
		}
		// The system and the homeserver take their time to answer.
		go func() {
			a.push.register(accounts, again)
			a.refreshPushRegistrations()
		}()
	})
}

func (a *App) refreshPushRegistrations() {
	if !mobile.PushSupported() {
		return
	}
	go func() {
		regs, err := mobile.PushRegistrations()
		if err != nil {
			return
		}
		a.postToRoot(func(cx *core.Scope) {
			a.push.regs = regs
			chosen := a.prefs.Get().PushDistributor
			active := a.push.hasActiveFor(chosen)
			if active {
				a.push.refused = false
				a.push.lastFailure = ""
			}
			if a.push.active != nil && a.push.active.GetUntracked() != active {
				a.push.active.Set(active)
			}
			a.push.bumpState()
		})
	}()
}

// retryPush re-sends REGISTER to the chosen distributor and refreshes status.
func (a *App) retryPush() {
	accounts := a.accounts
	if accounts == nil || !mobile.PushSupported() {
		return
	}
	a.push.refused = false
	a.push.lastFailure = ""
	a.push.bumpState()
	go func() {
		a.push.register(accounts, true)
		a.refreshPushRegistrations()
	}()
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

// OnPushRegistered hears that a distributor returned an endpoint and Crychic
// registered it on the homeserver.
func (a *App) OnPushRegistered() {
	a.postToRoot(func(cx *core.Scope) {
		a.push.refused = false
		a.push.lastFailure = ""
		a.refreshPushRegistrations()
	})
}

// OnPushFailed hears that the app chosen to receive push messages refused.
func (a *App) OnPushFailed(reason mobile.PushFailure) {
	log.Warn().Str("reason", string(reason)).Msg("Push distributor refused registration")
	a.postToRoot(func(cx *core.Scope) {
		a.push.lastFailure = reason
		switch reason {
		case mobile.PushFailureAction:
			a.push.refused = true
			a.push.bumpState()
			a.showToast(locales.SettingsNotifPushAttention(cx))
			a.refreshPushRegistrations()
			return
		case mobile.PushFailureVAPID:
			// It takes no messages from homeservers, now or later.
			a.savePrefs(func(p *config.Preferences) { p.PushDistributor = "" })
		default:
			a.push.refused = true
		}
		a.push.bumpState()
		a.showToast(locales.SettingsNotifPushFailed(cx))
		a.refreshPushRegistrations()
	})
}

// pushGroup lets the user choose the app that receives push messages and see
// its registration status.
func (a *App) pushGroup(cx *core.Scope, disabled func() bool) core.Node {
	if !mobile.PushSupported() {
		return nil
	}
	a.push.ensureSignals(cx)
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
		a.refreshPushRegistrations()
	})

	return core.Show{
		When: func() bool { return installed.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				_ = a.push.stateRev.Get()
				list := *installed.Get()
				chosenID := a.prefs.Get().PushDistributor
				var chosen mobile.PushDistributor
				if i := slices.IndexFunc(list, func(d mobile.PushDistributor) bool { return d.ID == chosenID }); i >= 0 {
					chosen = list[i]
				}
				rows := []core.Node{a.pushAppRow(cx, list, disabled)}
				if chosenID != "" {
					rows = append(rows, a.pushStatusRow(cx, chosenID, chosen))
				}
				return withTestID(a.adwPreferencesGroupFunc(cx,
					func() string { return locales.SettingsNotifGroupPush(cx) },
					func() string { return locales.SettingsNotifGroupPushDesc(cx) },
					rows...), "settings-push")
			})
		},
	}
}

func (a *App) pushStatusRow(cx *core.Scope, chosenID string, chosen mobile.PushDistributor) core.Node {
	active := a.push.hasActiveFor(chosenID)
	appName := chosen.Name
	if appName == "" {
		appName = chosenID
	}
	subtitle := func() string {
		if chosen.ID == "" {
			return locales.SettingsNotifPushUnavailable(cx)
		}
		if a.push.lastFailure == mobile.PushFailureAction {
			return locales.SettingsNotifPushWaitingAction(cx, appName)
		}
		if a.push.lastFailure != "" {
			return locales.SettingsNotifPushFailed(cx)
		}
		if active {
			return locales.SettingsNotifPushActive(cx)
		}
		return locales.SettingsNotifPushPending(cx, appName)
	}
	var suffix core.Node
	if !active && chosen.ID != "" {
		suffix = withTestID(
			a.adwCompactButton(cx, func() string { return locales.SettingsNotifPushRetry(cx) }, adwButtonRegular, func() {
				a.retryPush()
			}),
			"settings-push-retry",
		)
	}
	return withTestID(
		a.adwActionRowFunc(cx,
			func() string { return locales.SettingsNotifPushStatus(cx) },
			subtitle,
			suffix,
			nil,
		),
		"settings-push-status",
	)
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
