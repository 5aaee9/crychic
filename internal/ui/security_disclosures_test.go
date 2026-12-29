// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestLogoutDialogsDiscloseEncryptionRecoveryRisk(t *testing.T) {
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HasSSSS = false
		s.Account.KeyBackup = state.KeyBackupUnset
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Single-device logout without recovery warns about key loss.
	a.logoutOpen.Set(true)
	app.Settle()
	app.Find("id:logout-encryption-warning")
	requireTexts(t, app, "Encryption keys on this device will be deleted. Without a recovery key or key backup, encrypted messages may become unreadable.")

	// With recovery active and another verified device, no key-loss warning.
	st.WithLock(func(s *state.Store) {
		s.Account.HasSSSS = true
		s.Account.KeyBackup = state.KeyBackupOn
	})
	devs := []matrix.OwnDeviceInfo{
		{DeviceID: "CUR", IsCurrent: true, Verified: true},
		{DeviceID: "OTHER", Verified: true},
	}
	a.ownDevices.list.Set(&devs)
	a.NotifyStateChanged()
	app.Settle()
	if app.Exists("id:logout-encryption-warning") {
		t.Fatal("logout warning shown even with recovery key and another verified device")
	}

	// With recovery active but this is the only verified device, remind about recovery key.
	onlyThis := []matrix.OwnDeviceInfo{
		{DeviceID: "CUR", IsCurrent: true, Verified: true},
		{DeviceID: "UNVER", Verified: false},
	}
	a.ownDevices.list.Set(&onlyThis)
	app.Settle()
	app.Find("id:logout-encryption-warning")
	requireTexts(t, app, "This is your only verified device. Make sure you have your recovery key saved before logging out.")

	// With key backup explicitly off, warn about key loss again.
	st.WithLock(func(s *state.Store) { s.Account.KeyBackup = state.KeyBackupOff })
	a.NotifyStateChanged()
	app.Settle()
	requireTexts(t, app, "Encryption keys on this device will be deleted. Without a recovery key or key backup, encrypted messages may become unreadable.")
	a.logoutOpen.Set(false)
	app.Settle()

	// Logout everywhere without recovery warns history will become unreadable.
	a.logoutAllOpen.Set(true)
	app.Settle()
	app.Find("id:account-logout-all-encryption-warning")
	requireTexts(t, app, "No recovery key or key backup is active. Signing out everywhere will make your encrypted message history unreadable.")

	// Logout everywhere with recovery reminds to keep recovery key saved.
	st.WithLock(func(s *state.Store) { s.Account.KeyBackup = state.KeyBackupOn })
	a.NotifyStateChanged()
	app.Settle()
	requireTexts(t, app, "Make sure you have your recovery key saved. You will need it to read encrypted history after signing back in.")
}

func TestRoomUpgradeRequiresConfirmationDialog(t *testing.T) {
	const oldRoom = id.RoomID("!old:example.org")
	const newRoom = id.RoomID("!new:example.org")

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[oldRoom] = &state.Room{ID: oldRoom, Name: "Old Room", Abbr: "OR"}
		s.Rooms[newRoom] = &state.Room{ID: newRoom, Name: "Old Room", Abbr: "OR"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.serverCapsFn = func() matrix.ServerCapabilities {
		return matrix.ServerCapabilities{
			Loaded:             true,
			DefaultRoomVersion: "11",
			StableRoomVersions: []id.RoomVersion{"10", "11"},
		}
	}
	var calls atomic.Int32
	var gotTarget id.RoomVersion
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanUpgrade: true}
		},
		upgradeRoomVersion: func(_ context.Context, roomID id.RoomID, target id.RoomVersion) (id.RoomID, error) {
			if roomID != oldRoom {
				t.Errorf("upgrade roomID = %q, want %q", roomID, oldRoom)
			}
			gotTarget = target
			calls.Add(1)
			return newRoom, nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	a.postToRoot(func(cx *core.Scope) {
		a.openDetailsPage(cx, oldRoom, detailsPageMain)
		a.detailsData.Set(&matrix.RoomDetails{
			ID:          oldRoom,
			Name:        "Old Room",
			Abbr:        "OR",
			RoomVersion: "10",
		})
	})
	app.Settle()

	app.Press("id:room-upgrade-open")
	app.Settle()
	if calls.Load() != 0 {
		t.Fatal("opening upgrade confirmation must not upgrade immediately")
	}
	requireTexts(t, app, "Upgrade Room to v11?", "This creates a new room on version 11 and permanently closes this room. This cannot be undone.")

	app.Press("id:room-upgrade-cancel")
	app.Settle()
	if calls.Load() != 0 || a.roomUpgradeTarget.Get() != nil {
		t.Fatal("cancelling upgrade confirmation should not upgrade")
	}

	app.Press("id:room-upgrade-open")
	app.Settle()
	app.Press("id:room-upgrade-confirm")
	waitUntil(t, app, "room upgrade finished", func() bool {
		return calls.Load() == 1 && a.roomUpgradeTarget.Get() == nil && a.selectedRoom.Get() == newRoom
	})
	if gotTarget != "11" {
		t.Fatalf("target version = %q, want 11", gotTarget)
	}
}

func TestUserDetailsKeyChangedBannerAndTrustConfirmation(t *testing.T) {
	const uid = id.UserID("@bob:example.org")
	const newMK = "NEWMASTERKEY1234567890"

	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.getUserEncryptionInfoFn = func(context.Context, id.UserID) (*matrix.UserEncryptionInfo, error) {
		return &matrix.UserEncryptionInfo{
			MasterKey:  newMK,
			KeyChanged: true,
		}, nil
	}
	var resetCalls atomic.Int32
	a.resetUserMasterKeyTOFUFn = func(_ context.Context, userID id.UserID, masterKey string) (*matrix.UserEncryptionInfo, error) {
		if userID != uid || masterKey != newMK {
			t.Errorf("reset args = (%q, %q), want (%q, %q)", userID, masterKey, uid, newMK)
		}
		resetCalls.Add(1)
		return &matrix.UserEncryptionInfo{
			MasterKey:  newMK,
			KeyChanged: false,
		}, nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      uid,
		DisplayName: "Bob",
		Abbr:        "B",
		InRoom:      true,
	})
	a.userDetailsID.Set(uid)
	waitUntil(t, app, "key-changed banner loaded", func() bool {
		return app.Exists("id:user-details-key-changed-banner")
	})

	bannerY := app.Find("id:user-details-key-changed-banner").WindowFrame().Origin.Y
	encGroupY := app.Find("text:\"Encryption & Security\"").WindowFrame().Origin.Y
	if bannerY >= encGroupY {
		t.Fatalf("key-changed banner Y=%.1f should appear above Encryption & Security Y=%.1f", bannerY, encGroupY)
	}

	// Pressing Trust New Key opens a confirmation dialog instead of resetting immediately.
	app.Press("id:user-details-trust-new-key")
	app.Settle()
	if resetCalls.Load() != 0 {
		t.Fatal("pressing Trust New Key must ask for confirmation first")
	}
	requireTexts(t, app, "Trust New Identity Key?", newMK)

	app.Press("id:trust-new-key-cancel")
	app.Settle()
	if resetCalls.Load() != 0 || a.trustNewKeyTarget.Get() != nil {
		t.Fatal("cancelling Trust New Key should not reset trust")
	}

	app.Press("id:user-details-trust-new-key")
	app.Settle()
	app.Press("id:trust-new-key-confirm")
	waitUntil(t, app, "trust reset applied", func() bool {
		return resetCalls.Load() == 1 && a.trustNewKeyTarget.Get() == nil && !app.Exists("id:user-details-key-changed-banner")
	})
	requireTexts(t, app, "Trusted (TOFU)")
}

func TestChatHeaderEncryptionBadgeStates(t *testing.T) {
	const rid = id.RoomID("!enc:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.VerificationChecked = true
		s.Account.Verified = true
		s.Account.HasCrossSigning = true
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Secret", Abbr: "S", IsEncrypted: true}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	if got := app.Find("id:chat-header-encryption-badge").Props.Label; got != "End-to-end encrypted" {
		t.Fatalf("verified badge label = %q, want End-to-end encrypted", got)
	}

	st.WithLock(func(s *state.Store) {
		s.Account.TrustChain = state.MatrixTrustChain{
			Loaded:               true,
			DeviceKey:            "DEVKEY",
			SelfSigningSignature: state.SignatureValid,
			DeviceSignature:      state.SignatureMissing,
		}
	})
	a.NotifyStateChanged()
	app.Settle()
	if got := app.Find("id:chat-header-encryption-badge").Props.Label; got != "End-to-end encrypted. This device is not verified." {
		t.Fatalf("unverified badge label = %q", got)
	}

	st.WithLock(func(s *state.Store) {
		s.Account.Verified = true
		s.Account.TrustChain = state.MatrixTrustChain{
			Loaded:         true,
			FirstMasterKey: "OLDKEY",
			MasterKey:      "NEWKEY",
		}
	})
	a.NotifyStateChanged()
	app.Settle()
	if got := app.Find("id:chat-header-encryption-badge").Props.Label; got != "End-to-end encrypted. Your identity key changed." {
		t.Fatalf("key-changed badge label = %q", got)
	}
}

func TestCreateRoomEncryptionSubtitle(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Create room discloses E2EE cannot be turned off.
	a.openCreateRoom(createRoomTarget{})
	app.Settle()
	requireTexts(t, app, "End-to-End Encryption", "Cannot be turned off once enabled.")
	a.createRoomOpen.Set(false)
	app.Settle()
}

func TestLeaveInviteOnlyRoomNotice(t *testing.T) {
	const inviteRoom = id.RoomID("!priv:example.org")
	const publicRoom = id.RoomID("!pub:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[inviteRoom] = &state.Room{ID: inviteRoom, Name: "Private", Abbr: "P"}
		s.Rooms[publicRoom] = &state.Room{ID: publicRoom, Name: "Public", Abbr: "U"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.roomJoinRuleFn = func(rid id.RoomID) event.JoinRule {
		if rid == inviteRoom {
			return event.JoinRuleInvite
		}
		return event.JoinRulePublic
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	// Leave invite-only room warns a new invite is needed to rejoin.
	a.leaveRoomTarget.Set(inviteRoom)
	app.Settle()
	app.Find("id:leave-invite-only-note")
	requireTexts(t, app, "This room is invite-only. You will need a new invite to rejoin.")

	// Leave public room omits the invite-only warning.
	a.leaveRoomTarget.Set(publicRoom)
	app.Settle()
	if app.Exists("id:leave-invite-only-note") {
		t.Fatal("public room should not show invite-only rejoin warning")
	}
}
