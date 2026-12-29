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

	a.pinnedOpen.Set(true)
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
	if a.pinnedOpen.Get() || a.hasActiveModal() || active.Get() || a.selectedRoom.Get() != room {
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
	a.pinnedOpen.Set(true)
	app.Settle()
	a.scannedText.Set("first")
	app.Settle()
	if got := len(a.activeModals.Get()); got != 2 {
		t.Fatalf("modal depth = %d, want 2", got)
	}

	app.Back()
	app.Settle()
	if a.scannedText.Get() != "" || !a.pinnedOpen.Get() || len(a.activeModals.Get()) != 1 {
		t.Fatal("platform back should close only the top dialog")
	}
	if !a.hasHigherPriorityBack(a.rootCx) || !a.handleBack(a.rootCx) {
		t.Fatal("root back did not handle the remaining dialog")
	}
	app.Settle()
	if a.pinnedOpen.Get() || a.hasActiveModal() || a.canHandleBack(a.rootCx) {
		t.Fatal("back should be available to Android after the last dialog closes")
	}
}

func TestModalStackReopenDuringExit(t *testing.T) {
	a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"})
	a.scannedText.Set("first")
	app.Advance(time.Second)
	a.scannedText.Set("")
	app.Advance(0)
	if a.hasActiveModal() || !app.Exists("role:dialog") {
		t.Fatal("exiting dialog should remain mounted but inactive")
	}
	a.scannedText.Set("second")
	app.Advance(time.Second)
	if got := len(a.activeModals.Get()); got != 1 {
		t.Fatalf("modal depth after reopening during exit = %d, want 1", got)
	}
	a.scannedText.Set("")
	app.Advance(time.Second)
	if a.hasActiveModal() {
		t.Fatal("reopened dialog left a stale entry")
	}
}

func TestModalStackAccountResetKeepsRootDialog(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.pinnedOpen.Set(true)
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
