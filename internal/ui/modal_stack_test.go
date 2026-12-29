// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestModalStackBlocksComposerPaste(t *testing.T) {
	a, app, _, room, _ := newJumpBackTestApp(t, 1, 900, 600, nil)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.ClipboardFiles = []string{(&url.URL{Scheme: "file", Path: path}).String()}
	active := core.NewMemo(a.rootCx, activeModalHostKey.Use(a.rootCx).hasActiveModal)
	if active.Get() || composerInputFocused(app) {
		t.Fatal("expected an uncovered, unfocused composer")
	}

	a.openPinnedMessages()
	app.Settle()
	if !a.hasActiveModal() || !active.Get() {
		t.Fatal("Pinned Messages did not register as an active modal")
	}
	app.Key("ctrl+v")
	app.Settle()
	if got := a.uploads.Len(); got != 0 {
		t.Fatalf("paste behind Pinned Messages queued %d uploads", got)
	}

	app.Key("escape")
	app.Settle()
	if a.hasModal("pinned-messages") || a.hasActiveModal() || active.Get() || a.selectedRoom.Get() != room {
		t.Fatal("Escape should close only Pinned Messages and release the composer")
	}

	// nsgo also masks shortcuts under a native modal. Exercise the composer
	// guard on its own, with just the registration and no covering view.
	owner := a.rootCx.Child()
	a.trackActiveModal(owner, func() bool { return true }, func() {})
	app.Settle()
	if !active.Get() || composerInputFocused(app) {
		t.Fatal("expected only the modal registration to block the composer shortcut")
	}
	app.Key("ctrl+v")
	app.Settle()
	if got := a.uploads.Len(); got != 0 {
		t.Fatalf("composer ignored modal registration and queued %d uploads", got)
	}
	owner.Dispose()
	if active.Get() {
		t.Fatal("disposing the modal owner left a stale registration")
	}
	app.Key("ctrl+v")
	waitUntil(t, app, "clipboard upload after dialog closed", func() bool { return a.uploads.Len() == 1 })
}

func TestModalStackBackTakesOneDialog(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.openPinnedMessages()
	app.Settle()
	a.showScannedText("first")
	app.Settle()
	if got := len(a.activeModals.Get()); got != 2 {
		t.Fatalf("modal depth = %d, want 2", got)
	}

	app.Back()
	app.Settle()
	if a.hasModal("scanned-text") || !a.hasModal("pinned-messages") || len(a.activeModals.Get()) != 1 {
		t.Fatal("platform back should close only the top dialog")
	}
	if !a.hasHigherPriorityBack(a.rootCx) || !a.handleBack(a.rootCx) {
		t.Fatal("root back did not handle the remaining dialog")
	}
	app.Settle()
	if a.hasModal("pinned-messages") || a.hasActiveModal() || a.canHandleBack(a.rootCx) {
		t.Fatal("back should be available to Android after the last dialog closes")
	}
}

func TestModalStackPopupBackPriority(t *testing.T) {
	const room = id.RoomID("!lobby:example.org")
	env := mobileTestEnv()
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "Lobby"}
	})
	a.showScannedText("first")
	app.Settle()
	app.Post(func() { a.openDetailsPage(a.rootCx, room, detailsPageAdvanced) })
	app.Settle()
	// Replacing the covered dialog's target must not move it above Details.
	a.showScannedText("second")
	app.Settle()

	canceled := false
	a.registerPendingLoad(func() { canceled = true })
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Settle()
	app.Back()
	app.Settle()
	if canceled || a.currentDetailsPage() != detailsPageAdvanced || len(a.activeModals.Get()) != 2 {
		t.Fatal("keyboard back reached the load or a dialog")
	}
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	app.Back()
	app.Settle()
	if !canceled || a.currentDetailsPage() != detailsPageAdvanced || len(a.activeModals.Get()) != 2 {
		t.Fatal("back should cancel only the pending load")
	}
	if !a.handleBack(a.rootCx) {
		t.Fatal("root back missed the top dialog")
	}
	app.Settle()
	if a.currentDetailsPage() != detailsPageMain || a.detailsRoom.Get() != room {
		t.Fatal("root back should pop the top dialog's subpage")
	}
	app.Back()
	app.Settle()
	if a.detailsRoom.Get() != "" || !a.hasModal("scanned-text") || !app.Exists("text:second") || len(a.activeModals.Get()) != 1 {
		t.Fatal("closing Details should uncover the updated dialog")
	}
	app.Back()
	app.Settle()
	if a.hasModal("scanned-text") || a.hasActiveModal() {
		t.Fatal("last back should close the uncovered dialog")
	}
}

func TestModalStackReopenDuringExit(t *testing.T) {
	a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"})
	a.showScannedText("first")
	app.Advance(time.Second)
	viewID := app.Find("id:scanned-text").ID
	a.dismissModal("scanned-text")
	app.Advance(0)
	if a.hasActiveModal() || !app.Exists("role:dialog") {
		t.Fatal("exiting dialog should remain mounted but inactive")
	}
	a.showScannedText("second")
	app.Advance(time.Second)
	if app.Find("id:scanned-text").ID != viewID {
		t.Fatal("reopening during exit remounted the dialog body")
	}
	if got := len(a.activeModals.Get()); got != 1 {
		t.Fatalf("modal depth after reopening during exit = %d, want 1", got)
	}
	a.dismissModal("scanned-text")
	app.Advance(time.Second)
	if a.hasActiveModal() || app.Exists("id:scanned-text") {
		t.Fatal("reopened dialog left a stale entry or view")
	}
}

func TestModalStackAccountResetKeepsRootDialog(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.openPinnedMessages()
	app.Settle()
	a.downloadsOpen.Set(true)
	app.Settle()
	if got := len(a.activeModals.Get()); got != 2 {
		t.Fatalf("modal depth before reset = %d, want 2", got)
	}
	app.Post(a.resetAccountView)
	app.Settle()
	if !a.downloadsOpen.Get() || len(a.activeModals.Get()) != 1 {
		t.Fatal("account reset should remove only the account dialog")
	}
	app.Back()
	app.Settle()
	if a.downloadsOpen.Get() || a.hasActiveModal() {
		t.Fatal("root dialog did not release the stack after account reset")
	}
}
