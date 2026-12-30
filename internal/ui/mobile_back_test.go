// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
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
	app.Focus(composerEditorSel)
	app.Settle()
	if !composerInputFocused(app) {
		t.Fatal("composer input did not take focus")
	}

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("selectedRoom = %q after back with keyboard open, want room kept", got)
	}
	if composerInputFocused(app) {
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

func TestPredictiveBackSettingsTargets(t *testing.T) {
	a, app := newMobileFullScreenTestApp(t, mobileTestEnv(), 390, 844, nil)
	a.openSettingsTab("translation-service")
	app.Settle()
	for _, key := range []string{"translation-service", "translation"} {
		page := app.Find("id:settings-page-" + key).ID
		gesture := app.StartBack(core.BackEdgeLeft, 0.35)
		if preview := app.BackPreview(); preview.Moving != page || preview.Uncovered != 0 {
			t.Fatalf("%s: preview=%+v, want only page %v", key, preview, page)
		}
		gesture.Cancel()
		if app.Find("id:settings-page-"+key).ID != page {
			t.Fatal("cancel remounted the page")
		}
		app.StartBack(core.BackEdgeLeft, 0.8).Finish()
		app.Settle()
		if !a.settingsOpen.Get() || app.Exists("id:settings-page-"+key) {
			t.Fatalf("gesture should pop just %s", key)
		}
	}
	section := app.StartBack(core.BackEdgeLeft, 0.6)
	pane := app.BackPreview()
	if pane.Moving == 0 || pane.Uncovered == 0 {
		t.Fatalf("missing section preview: %+v", pane)
	}
	section.Finish()
	app.Settle()
	if !a.settingsOpen.Get() || a.settingsShowPage.Get() {
		t.Fatal("leaving the section should show the settings index")
	}
	dialog := app.StartBack(core.BackEdgeLeft, 0.6)
	if preview := app.BackPreview(); preview.Moving == 0 || preview.Moving == pane.Moving || preview.Uncovered == 0 {
		t.Fatalf("missing popup preview: %+v", preview)
	}
	dialog.Finish()
	app.Settle()
	if a.settingsOpen.Get() || app.Exists("role:dialog") {
		t.Fatal("finishing the popup preview left settings open")
	}
}

func TestPredictiveThreadBack(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	messages := openTestMessages(rid, 2)
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = messages
	})
	a.selectRoom(rid)
	app.Settle()
	a.openThread(rid, messages[0].EventID)
	app.Settle()
	page := app.Find("id:thread-page").ID
	gesture := app.StartBack(core.BackEdgeRight, 0.4)
	if preview := app.BackPreview(); preview.Moving != page || preview.Uncovered == 0 {
		t.Fatalf("thread preview = %+v, page %v", preview, page)
	}
	gesture.Cancel()
	app.Settle()
	if !a.threadPageOpen() {
		t.Fatal("cancel closed thread")
	}
	app.StartBack(core.BackEdgeLeft, 0.5).Finish()
	app.Settle()
	if a.threadPageOpen() || a.selectedRoom.Get() != rid {
		t.Fatal("back should only close thread")
	}
}

func TestPredictiveSearchBack(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	app.Resize(390, 844)
	a.openGlobalSearch()
	app.Settle()
	a.globalSearchQuery.Set("alice")
	app.Settle()
	gesture := app.StartBack(core.BackEdgeLeft, 0.2)
	gesture.Progress(0.6)
	if got := app.Find("id:search-panel").Style.Opacity; got < 0.39 || got > 0.41 {
		t.Fatalf("search opacity = %v", got)
	}
	gesture.Cancel()
	app.Settle()
	if a.globalSearchQuery.Get() != "alice" || app.Find("id:search-panel").Style.Opacity != 1 {
		t.Fatal("cancel changed the query or left the search panel faded")
	}
	app.StartBack(core.BackEdgeRight, 0.7).Finish()
	app.Settle()
	if a.globalSearchOpen.Get() || app.Exists("id:search-panel") {
		t.Fatal("back did not dismiss search")
	}
}

func TestMobileBackStepsThroughSettings(t *testing.T) {
	a, st, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.matrix = matrix.NewLocalService(st)
	t.Cleanup(func() { a.matrix = nil })

	app.Resize(390, 844)
	a.openSettings()
	app.Settle()
	app.Press(`role:dialog >> text:"Storage & Network"`)
	app.Settle()
	app.Find("text:Cached Media")
	app.Press("id:storage-chats-row")
	app.Settle()
	app.Find("id:storage-chats-page")
	gesture := app.StartBack(core.BackEdgeRight, 0.5)
	if preview := app.BackPreview(); preview.Moving == 0 || preview.Uncovered != 0 {
		t.Fatalf("expected a native settings page pop, got %+v", preview)
	}
	gesture.Cancel()
	app.Settle()
	app.Find("id:storage-chats-page")
	app.StartBack(core.BackEdgeLeft, 0.5).Finish()
	app.Settle()
	if !a.settingsOpen.Get() {
		t.Fatal("first back closed settings from a subpage")
	}
	if app.Exists("id:storage-chats-page") {
		t.Fatal("first back did not leave the settings subpage")
	}
	app.Find("text:Cached Media")

	section := app.StartBack(core.BackEdgeRight, 0.6)
	if preview := app.BackPreview(); preview.Moving == 0 || preview.Uncovered == 0 {
		t.Fatalf("expected section preview, got %+v", preview)
	}
	section.Finish()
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
	a.openPinnedMessages()
	app.Settle()
	app.Find(`role:dialog >> text:"Pinned Messages"`)

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.hasModal("pinned-messages") {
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
	if got := a.currentDetailsPage(); got != detailsPageMain {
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
	app.Resize(390, 844)
	a.lightbox.Set(lightboxTargetFromMessage(msg))
	app.Advance(0)

	app.Key("f")
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatal("fullscreen did not open")
	}

	gesture := app.StartBack(core.BackEdgeLeft, 0.5)
	if preview := app.BackPreview(); preview.Moving != 0 {
		t.Fatalf("leaving fullscreen should not preview dismissal: %+v", preview)
	}
	gesture.Finish()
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

func TestMobileBackCancelsAddAccount(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	a.addingAccount.Set(true)
	app.Settle()

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if a.addingAccount.Get() {
		t.Fatal("back did not cancel Add account")
	}
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("selectedRoom = %q after back from Add account, want %q preserved", got, rid)
	}
	if app.BackUnhandled != before {
		t.Fatal("back cancelling Add account was unhandled")
	}
}

func TestMobileBackExitsMessageSelectionBeforeLeavingRoom(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 2)
	})
	a.selectRoom(rid)
	app.Settle()
	selected := openTestMessages(rid, 1)[0].EventID
	a.toggleMessageSelection(selected)
	app.Settle()
	if !a.hasSelectedMessages() {
		t.Fatal("message selection did not activate")
	}

	preview := app.StartBack(core.BackEdgeRight, 0)
	preview.Progress(0.5)
	for _, selector := range []string{"id:message-selection-header", "id:message-selection-indicator", "id:message-selection-bar"} {
		if got := app.Find(selector).Style.Opacity; got != 0.5 {
			t.Fatalf("%s opacity = %v", selector, got)
		}
	}
	preview.Cancel()
	app.Settle()
	if !a.isMessageSelected(selected) || app.Find("id:message-selection-header").Style.Opacity != 1 {
		t.Fatal("cancel failed to restore selection")
	}
	before := app.BackUnhandled
	app.StartBack(core.BackEdgeLeft, 0.7).Finish()
	app.Settle()
	if a.hasSelectedMessages() {
		t.Fatal("first back did not exit message selection")
	}
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("first back left the room (selectedRoom = %q), want %q", got, rid)
	}
	if app.BackUnhandled != before {
		t.Fatal("back exiting message selection was unhandled")
	}

	app.Back()
	app.Settle()
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("second back did not leave the room (selectedRoom = %q)", got)
	}
}

func TestMobileBackClosesComposerSuggestPopup(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice"},
		}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	app.Settle()
	app.Type(composerEditorSel, "@a")
	app.Settle()
	app.Find("id:composer-suggest-popup")

	before := app.BackUnhandled
	app.Back()
	app.Settle()
	if app.Exists("id:composer-suggest-popup") {
		t.Fatal("back did not close composer suggest popup")
	}
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("back closed room instead of suggest popup (selectedRoom = %q)", got)
	}
	if app.BackUnhandled != before {
		t.Fatal("back closing suggest popup was unhandled")
	}
}

func TestMobilePopupHandoffClosesWithoutAnimation(t *testing.T) {
	const (
		rid = id.RoomID("!lobby:example.org")
		uid = id.UserID("@alice:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Members[rid] = []state.Member{{UserID: uid, DisplayName: "Alice"}}
		s.Timelines[rid] = openTestMessages(rid, 1)
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(mobileTestEnv()))
	app.Settle()
	a.selectRoom(rid)
	a.rightPopup.Set("members")
	app.Settle()

	app.Post(func() { a.openUserDetails(a.rootCx, uid, rid) })
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != uid {
		t.Fatalf("userDetailsID = %q, want %q", got, uid)
	}
	if got := a.rightPopup.Get(); got != "" {
		t.Fatalf("rightPopup = %q, want closed immediately", got)
	}
	// The replaced members dialog must unmount immediately without lingering
	// in an exit animation alongside the incoming user details dialog.
	if app.Exists("role:dialog >> text:Members") {
		t.Fatalf("replaced Members dialog is still mounted (lingering exit animation); dialogs=%d", len(app.Query("role:dialog")))
	}

	app.Back()
	app.Settle()
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("userDetailsID = %q after back, want closed", got)
	}
	if got := a.selectedRoom.Get(); got != rid {
		t.Fatalf("selectedRoom = %q after back, want %q", got, rid)
	}
}

func TestMobileKeyboardDismissesOnDialogAndNavigation(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	env := mobileTestEnv()
	env.KeyboardHeight = 300
	a, _, app := newMobileBackTestApp(t, env, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 1)
	})
	a.selectRoom(rid)
	app.Settle()

	// Opening Room Details while the composer has the keyboard up dismisses it.
	app.Focus(composerEditorSel)
	app.Settle()
	if !composerInputFocused(app) {
		t.Fatal("composer did not take focus")
	}
	app.Post(func() { a.openDetails(a.rootCx, rid) })
	app.Settle()
	if composerInputFocused(app) {
		t.Fatal("opening Room Details did not dismiss the keyboard")
	}
	a.detailsRoom.Set("")
	app.Settle()

	// Leaving the room while the composer has the keyboard up dismisses it.
	app.Focus(composerEditorSel)
	app.Settle()
	if !composerInputFocused(app) {
		t.Fatal("composer did not re-focus")
	}
	app.Post(func() { a.leaveChat() })
	app.Settle()
	if app.Exists(composerEditorTextbox) && composerInputFocused(app) {
		t.Fatal("leaving room did not dismiss the keyboard")
	}
}

func TestMobilePopupPredictiveBackContinuesDownwardOnClose(t *testing.T) {
	st := state.NewStore()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	var open *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal(cx, uint64(0))
		a.language = core.NewMemo(cx, func() string { return "en" })
		a.rawWidth = core.NewSignal[float32](cx, 390)
		open = core.NewSignal(cx, true)
		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{
				a.adwPopup(cx, adwPopupSpec{
					Open:         open.Get,
					OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
					Title:        "Confirm",
					Width:        uiPt(320),
					Body:         []core.Node{core.Text{Content: "Popup body"}},
				}),
			},
		}
	}, nsgotest.Size(390, 720), nsgotest.Environment(mobileTestEnv()), nsgotest.ManualFrames())
	app.Advance(250 * time.Millisecond)

	findPopup := func() *nsgotest.View {
		t.Helper()
		views := app.Query("role:dialog")
		if len(views) < 2 {
			t.Fatalf("expected modal + popup role:dialog views, got %d", len(views))
		}
		return views[1]
	}
	popup := findPopup()
	restStyle := popup.Style
	if restStyle.Transform.TranslateY != 0 {
		t.Fatalf("rest TranslateY = %v, want 0", restStyle.Transform.TranslateY)
	}

	// Start predictive back: custom OnProgress owns the gesture (no built-in
	// preview) and drives the popup downward, smaller, and slightly dimmed.
	g := app.StartBack(core.BackEdgeLeft, 0.25)
	if bp := app.BackPreview(); bp.Moving != 0 {
		t.Fatalf("expected custom OnProgress to own popup back, got BackPreview=%+v", bp)
	}
	g.Progress(0.64)
	dragStyle := findPopup().Style
	if dragStyle.Transform.TranslateY <= 0 {
		t.Fatalf("drag TranslateY = %v, want > 0 (downward)", dragStyle.Transform.TranslateY)
	}
	if dragStyle.Transform.Scale >= 1 || dragStyle.Transform.Scale <= 0 {
		t.Fatalf("drag Scale = %v, want in (0, 1)", dragStyle.Transform.Scale)
	}
	if dragStyle.Opacity >= 1 {
		t.Fatalf("drag Opacity = %v, want < 1", dragStyle.Opacity)
	}

	// Cancelling keeps the popup open and restores it to rest.
	g.Cancel()
	app.Advance(250 * time.Millisecond)
	if !open.Get() {
		t.Fatal("cancelled back gesture closed the popup")
	}
	if got := findPopup().Style.Transform.TranslateY; got != 0 {
		t.Fatalf("after cancel TranslateY = %v, want 0", got)
	}

	// Completing predictive back closes the popup and EndingStyle continues
	// strictly further downward, smaller, and to Opacity 0.
	g2 := app.StartBack(core.BackEdgeLeft, 0.25)
	g2.Progress(1.0)
	maxDrag := findPopup().Style
	g2.Finish()
	if open.Get() {
		t.Fatal("finished back gesture did not close the popup")
	}
	// Before the exit transition finishes, the dialog is in its closing phase
	// with EndingStyle applied.
	endStyle := findPopup().Style
	if endStyle.Transform.TranslateY <= maxDrag.Transform.TranslateY {
		t.Fatalf("closing TranslateY = %v, want > max drag TranslateY (%v)", endStyle.Transform.TranslateY, maxDrag.Transform.TranslateY)
	}
	if endStyle.Transform.Scale >= maxDrag.Transform.Scale {
		t.Fatalf("closing Scale = %v, want < max drag Scale (%v)", endStyle.Transform.Scale, maxDrag.Transform.Scale)
	}
	if endStyle.Opacity != 0 {
		t.Fatalf("closing Opacity = %v, want 0", endStyle.Opacity)
	}

	app.Advance(300 * time.Millisecond)
	if app.Exists("role:dialog") {
		t.Fatal("popup still mounted after close transition settled")
	}
}
