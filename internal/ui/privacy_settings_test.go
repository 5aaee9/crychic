// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestPrivacySettingsBlockInvitesToggleAndSync(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			SyncStatus:  "ok",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)

	release := make(chan error)
	var called []bool
	a.setBlockInvitesFn = func(_ context.Context, block bool) error {
		called = append(called, block)
		err := <-release
		if err == nil {
			st.WithLock(func(s *state.Store) {
				s.Account.BlockInvites = block
			})
			a.NotifyStateChanged()
		}
		return err
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.openSettingsTab("privacy")
	app.Settle()

	texts := app.Texts()
	for _, want := range []string{"Privacy & Security", "Room Keys", "Invites", "Block all room invites"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("expected %q in Privacy settings texts %v", want, texts)
		}
	}

	switchSel := "label:Block all room invites"
	sw := app.Find(switchSel)
	if sw.Props.Checked {
		t.Fatal("expected Block all room invites switch initially unchecked")
	}

	// Toggle on: switch becomes optimistically checked and disabled while saving.
	app.Press(switchSel)
	app.Settle()
	sw = app.Find(switchSel)
	if !sw.Props.Checked {
		t.Fatal("expected switch optimistically checked while saving")
	}
	if !sw.Props.Disabled {
		t.Fatal("expected switch disabled while save is in flight")
	}

	// Complete save successfully: switch stays checked and re-enables.
	release <- nil
	waitUntil(t, app, "block invites saved", func() bool {
		n := app.Find(switchSel)
		return n.Props.Checked && !n.Props.Disabled
	})
	if len(called) != 1 || !called[0] {
		t.Fatalf("called = %v, want [true]", called)
	}

	// Toggle off with server error: reverts to checked and shows error toast.
	app.Press(switchSel)
	app.Settle()
	release <- errors.New("server failed")
	waitUntil(t, app, "block invites rolled back after failure", func() bool {
		n := app.Find(switchSel)
		return n.Props.Checked && !n.Props.Disabled && a.toastText.Get() != ""
	})
	if got := a.toastText.Get(); got != "Could not update invite setting: server failed" {
		t.Fatalf("toast = %q, want error toast", got)
	}

	// Live sync from another device clears BlockInvites and updates switch live.
	st.WithLock(func(s *state.Store) {
		s.Account.BlockInvites = false
	})
	a.NotifyStateChanged()
	waitUntil(t, app, "switch reflects live sync", func() bool {
		return !app.Find(switchSel).Props.Checked
	})

	// Verify the merged page updates when the locale changes.
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Advance(0)
	zhTexts := app.Texts()
	for _, want := range []string{"隐私与安全", "房间密钥", "邀请", "屏蔽所有房间邀请"} {
		if !slices.Contains(zhTexts, want) {
			t.Fatalf("expected %q in zh-Hans Privacy settings texts %v", want, zhTexts)
		}
	}
}

func TestLinkPreviewSettingsFollowServerAndMasterSwitch(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org", SyncStatus: "ok"}
	})
	prefs := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefs, st)
	caps := matrix.ServerCapabilities{Loaded: true, PreviewURLEnabled: true}
	a.serverCapsFn = func() matrix.ServerCapabilities { return caps }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("privacy")
	app.Settle()

	const main, enc = "label:Link Previews", "label:Previews in Encrypted Rooms"
	if sw := app.Find(main); !sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("link previews switch = checked %v disabled %v, want on and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
	if sw := app.Find(enc); sw.Props.Checked || sw.Props.Disabled {
		t.Fatal("encrypted previews should default off and be enabled")
	}

	app.Press(main)
	app.Settle()
	if !a.accountPrefs().Get().DisableURLPreviews {
		t.Fatal("turning link previews off did not save")
	}
	if app.Exists(enc) {
		t.Fatal("encrypted previews switch stays visible with link previews off")
	}

	caps.PreviewURLEnabled = false
	a.NotifyStateChanged()
	app.Settle()
	if sw := app.Find(main); sw.Props.Checked || !sw.Props.Disabled {
		t.Fatal("link previews switch should be off and disabled when the server has them off")
	}
	if app.Exists(enc) {
		t.Fatal("encrypted previews switch stays visible when server disables previews")
	}
	if !slices.Contains(app.Texts(), "Your server does not provide link previews") {
		t.Fatal("missing server-disabled explanation")
	}
}

func TestDirectCallPrivacySettings(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org", SyncStatus: "ok"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("privacy")
	app.Settle()

	const prefer, alongside, relay = "label:Prefer Direct Calls", "label:Allow Alongside Call Server", "label:Always Relay Direct Calls"
	if sw := app.Find(prefer); sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("prefer switch = checked %v disabled %v, want off and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
	if sw := app.Find(alongside); sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("alongside switch = checked %v disabled %v, want off and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
	if sw := app.Find(relay); sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("relay switch = checked %v disabled %v, want off and enabled", sw.Props.Checked, sw.Props.Disabled)
	}

	app.Press(prefer)
	app.Press(alongside)
	app.Press(relay)
	app.Settle()
	got := a.accountPrefs().Get().DirectCalls
	if got.Policy != config.DirectCallDirectChats || !got.PreferDirect || !got.AllowAlongside || !got.RelayOnly {
		t.Fatalf("saved direct calls = %+v, want dm+prefer+alongside+relay", got)
	}

	app.Press("text:Off")
	app.Settle()
	if got := a.accountPrefs().Get().DirectCalls; got.Policy != config.DirectCallOff {
		t.Fatalf("policy = %q, want off", got.Policy)
	}
	for _, hidden := range []string{prefer, alongside, relay} {
		if app.Exists(hidden) {
			t.Fatalf("%s switch stays visible when direct calls are off", hidden)
		}
	}

	app.Press("text:All Rooms")
	app.Settle()
	if got := a.accountPrefs().Get().DirectCalls; got.Policy != config.DirectCallAllRooms || !got.AllowAlongside || !got.RelayOnly {
		t.Fatalf("policy after All Rooms = %+v, want all+alongside+relay", got)
	}
	if sw := app.Find(alongside); !sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("alongside switch when all = checked %v disabled %v, want checked and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
	if sw := app.Find(relay); !sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("relay switch when all = checked %v disabled %v, want checked and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
}

func TestPrivacySecurityGroupOrder(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 1200))
	a.openSettingsTab("privacy")
	app.Settle()

	statusY := app.Find(`text:"Matrix Encryption"`).WindowFrame().Origin.Y
	recoveryY := app.Find(`text:"Recovery"`).WindowFrame().Origin.Y
	neverSendY := app.Find(`text:"Never send encrypted messages to unverified sessions"`).WindowFrame().Origin.Y
	roomKeysY := app.Find(`text:"Export Room Keys"`).WindowFrame().Origin.Y

	if !(statusY < recoveryY && recoveryY < neverSendY && neverSendY < roomKeysY) {
		t.Fatalf("security order Y = status:%.1f recovery:%.1f neverSend:%.1f roomKeys:%.1f, want ascending",
			statusY, recoveryY, neverSendY, roomKeysY)
	}
}
