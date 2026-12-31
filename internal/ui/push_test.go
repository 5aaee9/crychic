// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"slices"
	"testing"

	nsgoandroid "github.com/nsgo-dev/nsgo/android"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
)

func androidWith(lifecycle core.Lifecycle) core.Environment {
	return core.Environment{OS: core.OSAndroid, Lifecycle: lifecycle}
}

// openNotificationSettings opens the notification settings of a, which has no
// homeserver to ask about email.
func openNotificationSettings(a *App) {
	withThreePIDs(newFakeThreePIDs())(a)
	a.emailNotifyAPI = &fakeEmailNotify{}
	a.openSettingsTab("notifications")
}

func TestPushFollowsTheChosenApp(t *testing.T) {
	mobile.OnPush(func(*mobile.PushRun) error { return nil })
	t.Cleanup(func() { mobile.OnPush(nil) })
	ntfy := mobile.PushDistributor{ID: "io.heckel.ntfy", Name: "ntfy"}
	a, _, alice, bob, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{}, nsgotest.Push(ntfy),
		nsgotest.Environment(androidWith(core.LifecycleActive)))
	registered := func(what string, want ...string) {
		t.Helper()
		slices.Sort(want)
		waitUntil(t, app, what, func() bool {
			return slices.Equal(slices.Sorted(maps.Keys(app.PushRegistrations())), want)
		})
	}
	choose := func(option string) {
		t.Helper()
		app.Press("id:settings-push-app")
		app.Settle()
		app.Press("role:menuitemradio >> text:" + option)
		app.Settle()
	}
	app.Settle()
	registered("nothing registered until the user chooses")

	openNotificationSettings(a)
	waitUntil(t, app, "choice shown", func() bool { return app.Exists("id:settings-push-app") })
	choose("ntfy")
	if got := a.prefsStore.Get().PushDistributor; got != ntfy.ID {
		t.Fatalf("chosen app = %q", got)
	}
	registered("both accounts registered", alice.ID, bob.ID)
	for account, r := range app.PushRegistrations() {
		if r.Distributor != ntfy.ID || r.Description != "" {
			t.Errorf("%s registered as %+v, want nothing said of the account", account, r)
		}
	}

	bob.Prefs.SetNotificationsEnabled(false)
	a.NotifyStateChanged()
	registered("only the account that notifies", alice.ID)

	// An app that asked for attention is asked again as the user comes back.
	a.OnPushFailed(mobile.PushFailureAction)
	app.Settle()
	requireTexts(t, app, "Open the app you chose to finish turning on instant notifications")
	if err := mobile.UnregisterPush(alice.ID); err != nil {
		t.Fatal(err)
	}
	app.SetEnvironment(androidWith(core.LifecycleBackground))
	app.Settle()
	registered("nothing asked while away")
	app.SetEnvironment(androidWith(core.LifecycleActive))
	registered("asked again", alice.ID)

	// One that can never deliver is no choice.
	a.OnPushFailed(mobile.PushFailureVAPID)
	registered("given up")
	if got := a.prefsStore.Get().PushDistributor; got != "" {
		t.Fatalf("chosen app = %q after it turned out unable", got)
	}

	choose("ntfy")
	registered("chosen again", alice.ID)
	choose("Off")
	registered("turned off")
}

func TestPushNeedsTheChosenAppInstalled(t *testing.T) {
	mobile.OnPush(func(*mobile.PushRun) error { return nil })
	t.Cleanup(func() { mobile.OnPush(nil) })
	a, _, alice, _, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{}, nsgotest.Push(),
		nsgotest.Environment(androidWith(core.LifecycleActive)))
	// Pre-existing endpoint on record must survive when PushDistributors misses the app.
	alice.Prefs.Save(func(p *config.AccountPreferences) { p.PushEndpoint = "https://ntfy.sh/up-existing" })
	alice.Prefs.Flush()
	a.savePrefs(func(p *config.Preferences) { p.PushDistributor = "io.heckel.ntfy" })
	openNotificationSettings(a)
	waitUntil(t, app, "group shown", func() bool { return app.Exists("id:settings-push") })
	requireTexts(t, app, "Get an App Such as ntfy")
	if got := app.PushRegistrations(); len(got) != 0 {
		t.Fatalf("registered with an app that is not there: %v", got)
	}
	if got := alice.Prefs.Get().PushEndpoint; got != "https://ntfy.sh/up-existing" {
		t.Fatalf("PushEndpoint = %q, want existing endpoint preserved when distributor is missing", got)
	}
}

func TestPushHiddenWithoutSupport(t *testing.T) {
	a, _, _, _, app := newMultiAccountTestApp(t)
	openNotificationSettings(a)
	app.Settle()
	if app.Exists("id:settings-push") {
		t.Fatal("offered where no push messages come")
	}
}

func TestPushGMSIsOptInAndKeepsAppBackgroundControls(t *testing.T) {
	mobile.OnPush(func(*mobile.PushRun) error { return nil })
	t.Cleanup(func() { mobile.OnPush(nil) })
	gms := mobile.PushDistributor{ID: mobile.PushDistributorGMS, Name: "microG Services"}
	a, _, alice, bob, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{},
		nsgotest.Push(gms),
		nsgotest.AndroidBackgroundControl(nsgoandroid.BackgroundStatus{}, nil),
		nsgotest.Environment(androidWith(core.LifecycleActive)))
	openNotificationSettings(a)
	waitUntil(t, app, "push choice shown", func() bool { return app.Exists("id:settings-push-app") })
	if len(app.PushRegistrations()) != 0 || a.prefsStore.Get().PushDistributor != "" {
		t.Fatal("GMS selected before the user opted in")
	}
	app.Press("id:settings-push-app")
	app.Settle()
	app.Press("role:menuitemradio >> text:" + gms.Name)
	waitUntil(t, app, "both accounts registered with GMS", func() bool {
		regs := app.PushRegistrations()
		return regs[alice.ID].Distributor == gms.ID && regs[bob.ID].Distributor == gms.ID && app.Exists("id:settings-push-status")
	})
	if app.Exists("id:settings-bg-distributor") || !app.Exists("id:settings-bg-battery-btn") || !app.Exists("id:settings-bg-autostart-btn") {
		t.Fatal("GMS should show only Crychic's background controls")
	}
}

func TestPushStatusRetryAndBackgroundControls(t *testing.T) {
	mobile.OnPush(func(*mobile.PushRun) error { return nil })
	t.Cleanup(func() { mobile.OnPush(nil) })
	ntfy := mobile.PushDistributor{ID: "io.heckel.ntfy", Name: "ntfy"}
	selfSt := nsgoandroid.BackgroundStatus{IgnoringBatteryOptimizations: false, BackgroundRestricted: false}
	distSt := nsgoandroid.BackgroundStatus{IgnoringBatteryOptimizations: false}
	a, _, alice, _, app := newMultiAccountTestAppWith(t, &secretstoretest.Memory{},
		nsgotest.Push(ntfy),
		nsgotest.AndroidBackgroundControl(selfSt, map[string]nsgoandroid.BackgroundStatus{ntfy.ID: distSt}),
		nsgotest.Environment(androidWith(core.LifecycleActive)))

	a.savePrefs(func(p *config.Preferences) { p.PushDistributor = ntfy.ID })
	openNotificationSettings(a)
	waitUntil(t, app, "push status and background group shown", func() bool {
		return app.Exists("id:settings-push-status") && app.Exists("id:settings-push-background") && app.Exists("id:settings-bg-distributor")
	})
	requireTexts(t, app, "Waiting for ntfy to respond", "Optimized, may delay notifications", "ntfy Background Settings")
	if !app.Exists("id:settings-push-retry") {
		t.Fatal("expected Retry button while registration is pending")
	}

	// Clicking Retry re-triggers registration.
	app.Press("id:settings-push-retry")
	app.Settle()
	waitUntil(t, app, "registration present after retry", func() bool {
		_, ok := app.PushRegistrations()[alice.ID]
		return ok
	})

	// Once distributor returns an endpoint, status turns Active and Retry hides.
	if err := app.DeliverPush(t.Context(), mobile.PushEvent{
		Kind: mobile.PushRegistered, Instance: alice.ID, Endpoint: "https://ntfy.sh/up1",
	}); err != nil {
		t.Fatal(err)
	}
	a.OnPushRegistered()
	waitUntil(t, app, "push status active", func() bool {
		return !app.Exists("id:settings-push-retry")
	})
	requireTexts(t, app, "Active")

	// Background control buttons open battery, autostart, and distributor app settings.
	app.Press("id:settings-bg-battery-btn")
	app.Press("id:settings-bg-autostart-btn")
	app.Press("id:settings-bg-distributor-btn")
	waitUntil(t, app, "three background settings opened", func() bool {
		return len(app.OpenedAndroidBackgroundSettings()) == 3
	})
	want := []nsgotest.AndroidBackgroundSettingsOpen{
		{Target: nsgoandroid.BackgroundSettingsBattery, PackageID: ""},
		{Target: nsgoandroid.BackgroundSettingsAutoStart, PackageID: ""},
		{Target: nsgoandroid.BackgroundSettingsApp, PackageID: ntfy.ID},
	}
	if got := app.OpenedAndroidBackgroundSettings(); !slices.Equal(got, want) {
		t.Fatalf("opened background settings = %+v, want %+v", got, want)
	}
}
