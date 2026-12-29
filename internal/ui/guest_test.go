// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestLoginContinueAsGuestFlow(t *testing.T) {
	var mu sync.Mutex
	var calledHS []string
	var retErr error = matrix.ErrGuestRegistrationUnsupported

	fake := &fakeLoginAuth{
		discoverFn: func(_ context.Context, _ string) (*matrix.LoginInfo, error) {
			return &matrix.LoginInfo{
				HomeserverURL:    "https://example.org",
				ServerName:       "example.org",
				SupportsPassword: true,
			}, nil
		},
		registerGuestFn: func(_ context.Context, hs string) error {
			mu.Lock()
			defer mu.Unlock()
			calledHS = append(calledHS, hs)
			return retErr
		},
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.Initialized = true })
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.loginAuthOverride = fake

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	app.Type("role:textbox >> nth=0", "example.org")
	app.Press("label:Continue")
	waitUntil(t, app, "guest button shown", func() bool { return app.Exists("id:login-continue-guest") })

	app.Press("id:login-continue-guest")
	waitUntil(t, app, "guest unsupported error", func() bool {
		return slices.Contains(app.Texts(), "This homeserver does not allow guest access.")
	})

	mu.Lock()
	retErr = nil
	mu.Unlock()

	app.Press("id:login-continue-guest")
	waitUntil(t, app, "second guest call", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(calledHS) == 2 && calledHS[1] == "https://example.org"
	})
}

func TestGuestUpgradeSurvivesAccountSwitch(t *testing.T) {
	a, _, alice, bob, app := newMultiAccountTestApp(t)
	alice.Store.WithLock(func(st *state.Store) { st.Account.IsGuest = true })
	a.NotifyStateChanged()
	app.Settle()
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	defer close(release)
	a.upgradeGuestFn = func(ctx context.Context, _ matrix.RegisterRequest) error {
		started <- ctx
		<-release
		return ctx.Err()
	}
	app.Press("id:guest-banner-upgrade")
	app.Settle()
	app.Type("id:guest-upgrade-password >> role:textbox", "secret-123")
	app.Type("id:guest-upgrade-confirm >> role:textbox", "secret-123")
	app.Press("id:guest-upgrade-submit")
	waitUntil(t, app, "submitted guest upgrade", func() bool { return len(started) > 0 })
	ctx := <-started
	if !a.switchAccount(bob.ID) {
		t.Fatal("switch to Bob failed")
	}
	app.Settle()
	if a.hasModal("guest-upgrade") || app.Exists("id:guest-upgrade-password") {
		t.Fatal("guest upgrade dialog survived the switch")
	}
	if err := ctx.Err(); err != nil {
		t.Fatalf("switch interrupted the submitted upgrade: %v", err)
	}
}

func TestGuestWorkspaceRestrictionsAndUpgradeFlow(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.IsGuest = true
		s.Account.UserID = "@1234:example.org"
		s.Account.HomeserverURL = "https://example.org"
		s.Account.DisplayName = "1234"
		s.Account.SyncStatus = state.SyncOK
	})

	var mu sync.Mutex
	var reqs []matrix.RegisterRequest
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.upgradeGuestFn = func(_ context.Context, req matrix.RegisterRequest) error {
		mu.Lock()
		reqs = append(reqs, req)
		mu.Unlock()
		if req.Auth == nil {
			return &matrix.RegisterUIARequiredError{
				Session:    "sess-1",
				NextStage:  matrix.AuthTypeRegistrationToken,
				StageIndex: 1,
				StageCount: 1,
			}
		}
		st.WithLock(func(s *state.Store) {
			s.Account.IsGuest = false
			s.Account.DisplayName = "Alice"
		})
		a.NotifyStateChanged()
		return nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	app.Advance(0)

	// Guest banner and badge are visible; room creation is blocked.
	app.Find("id:guest-upgrade-banner")
	app.Find("id:guest-badge")
	if app.Exists("label:New Room") {
		t.Fatal("expected New Room button hidden for guest account")
	}
	a.openCreateRoom(createRoomTarget{})
	app.Settle()
	if a.hasModal("create-room") {
		t.Fatal("expected openCreateRoom to be ignored for guest account")
	}

	// Settings Account page shows upgrade row and Identity Server, and hides Devices.
	a.openSettingsTab("account")
	app.Settle()
	app.Find("id:settings-guest-upgrade-row")
	app.Find("id:identity-server-open-connect")
	if app.Exists("id:settings-devices-row") {
		t.Fatal("expected Devices row hidden for guest account")
	}

	// Settings Profile page disables display name editing.
	a.openSettingsTab("profile")
	app.Settle()
	if app.Exists("label:Edit display name") {
		t.Fatal("expected display name edit button hidden for guest account")
	}
	a.settingsOpen.Set(false)
	app.Settle()

	// Upgrade flow through banner -> password mismatch -> UIAA token -> success.
	app.Press("id:guest-banner-upgrade")
	app.Settle()
	app.Type("id:guest-upgrade-password >> role:textbox", "secret-123")
	app.Type("id:guest-upgrade-confirm >> role:textbox", "different")
	app.Press("id:guest-upgrade-submit")
	app.Settle()
	if !slices.Contains(app.Texts(), "Passwords do not match.") {
		t.Fatal("expected password mismatch error")
	}

	app.Press("id:guest-upgrade-cancel")
	app.Settle()
	app.Press("id:guest-banner-upgrade")
	app.Settle()
	app.Type("id:guest-upgrade-password >> role:textbox", "secret-123")
	app.Type("id:guest-upgrade-confirm >> role:textbox", "secret-123")
	app.Press("id:guest-upgrade-submit")
	waitUntil(t, app, "uia token step", func() bool { return app.Exists("id:guest-upgrade-token") })

	app.Type("id:guest-upgrade-token >> role:textbox", "tok-abc")
	app.Press("id:guest-upgrade-continue")
	waitUntil(t, app, "upgrade completed", func() bool {
		return !a.hasModal("guest-upgrade") && !app.Exists("id:guest-upgrade-banner")
	})

	mu.Lock()
	defer mu.Unlock()
	if len(reqs) != 2 {
		t.Fatalf("upgrade calls = %d, want 2", len(reqs))
	}
	if reqs[1].Auth == nil || reqs[1].Auth.Token != "tok-abc" || reqs[1].Auth.Stage != matrix.AuthTypeRegistrationToken {
		t.Fatal("incorrect upgrade UIAA response")
	}
}
