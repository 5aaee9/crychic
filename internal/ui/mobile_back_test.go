// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newMobileBackTestApp(t *testing.T, env core.Environment, seed func(*state.Store)) (*App, *state.Store, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		if seed != nil {
			seed(s)
		}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 720), nsgotest.Environment(env))
	app.Settle()
	return a, st, app
}

func mobileTestEnv() core.Environment {
	return core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
}

func TestMobileBackLeavesRoomForList(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	app.Settle()
	if got := a.activePane.Get(); got != paneChat {
		t.Fatalf("activePane = %q, want chat", got)
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("selectedRoom = %q after back, want none", got)
	}
	if got := a.activePane.Get(); got != paneRooms {
		t.Fatalf("activePane = %q after back, want rooms", got)
	}
	if app.BackUnhandled != before {
		t.Fatalf("back leaving a room was unhandled")
	}
}

func TestMobileBackLeavesInviteForList(t *testing.T) {
	const invID = id.RoomID("!invited:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Invites[invID] = state.Invite{RoomID: invID, Name: "Book Club", Abbr: "B"}
	})
	a.selectInvite(invID)
	app.Settle()
	if got := a.activePane.Get(); got != paneChat {
		t.Fatalf("activePane = %q, want chat", got)
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if got := a.selectedInvite.Get(); got != "" {
		t.Fatalf("selectedInvite = %q after back, want none", got)
	}
	if got := a.activePane.Get(); got != paneRooms {
		t.Fatalf("activePane = %q after back, want rooms", got)
	}
	if app.BackUnhandled != before {
		t.Fatalf("back leaving an invite was unhandled")
	}
}

func TestMobileBackHidesKeyboardBeforeLeavingRoom(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	env := mobileTestEnv()
	env.KeyboardHeight = 300
	a, _, app := newMobileBackTestApp(t, env, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	app.Settle()
	app.Focus("text:Message Lobby")
	app.Settle()
	if !app.Find("text:Message Lobby").Focused {
		t.Fatal("composer input did not take focus")
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("selectedRoom = %q after back with keyboard open, want room kept", got)
	}
	if app.Find("text:Message Lobby").Focused {
		t.Fatal("back with keyboard open did not dismiss the keyboard")
	}
	if app.BackUnhandled != before {
		t.Fatalf("back dismissing the keyboard was unhandled")
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Back()
	app.Settle()
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("selectedRoom = %q after second back, want none", got)
	}
}

func TestMobileBackStepsThroughSettings(t *testing.T) {
	a, st, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.matrix = matrix.NewLocalService(st)
	t.Cleanup(func() { a.matrix = nil })

	a.openSettingsTab("storage")
	app.Settle()
	app.Press(`role:dialog >> text:"Storage & Network"`)
	app.Settle()
	app.Find("text:Cached Media")
	app.Press("id:storage-chats-row")
	app.Settle()
	app.Find("id:storage-chats-page")

	app.Back()
	app.Settle()
	if !a.settingsOpen.Get() {
		t.Fatal("first back closed settings from a subpage")
	}
	if app.Exists("id:storage-chats-page") {
		t.Fatal("first back did not leave the settings subpage")
	}
	app.Find("text:Cached Media")

	app.Back()
	app.Settle()
	if !a.settingsOpen.Get() {
		t.Fatal("second back closed settings from a section page")
	}
	if app.Exists("text:Cached Media") {
		t.Fatal("second back did not return to the settings section list")
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.settingsOpen.Get() {
		t.Fatal("third back did not close settings")
	}
	if app.BackUnhandled != before {
		t.Fatal("back closing the settings dialog was unhandled")
	}
}

func TestMobileBackClosesDialog(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.pinnedOpen.Set(true)
	app.Settle()
	app.Find(`role:dialog >> text:"Pinned Messages"`)

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.pinnedOpen.Get() {
		t.Fatal("back did not close the dialog")
	}
	if app.BackUnhandled != before {
		t.Fatal("back closing the dialog was unhandled")
	}
}

func TestMobileBackDismissesKeyboardBeforeClosingDialog(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	env := mobileTestEnv()
	env.KeyboardHeight = 300
	a, _, app := newMobileBackTestApp(t, env, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	a.rightPopup.Set("members")
	app.Settle()
	app.Focus("role:dialog >> role:textbox")
	app.Settle()
	if !app.Find("role:dialog >> role:textbox").Focused {
		t.Fatal("dialog search input did not take focus")
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.rightPopup.Get() != "members" {
		t.Fatal("first back closed the dialog instead of dismissing the keyboard")
	}
	if app.Find("role:dialog >> role:textbox").Focused {
		t.Fatal("first back did not dismiss the keyboard")
	}
	if app.BackUnhandled != before {
		t.Fatal("back dismissing the keyboard in a dialog was unhandled")
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Back()
	app.Settle()
	if a.rightPopup.Get() != "" {
		t.Fatal("second back did not close the dialog")
	}
}

func TestMobileBackStepsOutOfDetailsSubpage(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
	})
	app.Post(func() {
		a.openDetailsPage(a.rootCx, rid, detailsPageAdvanced)
	})
	app.Settle()

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if got := a.detailsRoom.Get(); got != rid {
		t.Fatalf("first back closed details dialog (detailsRoom = %q)", got)
	}
	if got := a.detailsPage.Get(); got != detailsPageMain {
		t.Fatalf("detailsPage = %v after first back, want %v", got, detailsPageMain)
	}
	if app.BackUnhandled != before {
		t.Fatal("back leaving details subpage was unhandled")
	}

	app.Back()
	app.Settle()
	if got := a.detailsRoom.Get(); got != "" {
		t.Fatalf("detailsRoom = %q after second back, want closed", got)
	}
}

func TestMobileBackExitsLightboxFullscreenThenClosesIt(t *testing.T) {
	a, app, msg := newLightboxFullscreenApp(t, mobileTestEnv())
	a.lightbox.Set(lightboxTargetFromMessage(msg))
	app.Advance(0)

	app.Press("label:Fullscreen")
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatal("fullscreen did not open")
	}

	app.Back()
	app.Advance(0)
	if a.lightbox.Get() == nil {
		t.Fatal("first back closed the lightbox instead of leaving fullscreen")
	}
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatal("first back did not leave fullscreen")
	}

	app.Back()
	app.Advance(0)
	if a.lightbox.Get() != nil {
		t.Fatal("second back did not close the lightbox")
	}
}
