// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func TestNewIncomingShareRequest(t *testing.T) {
	if newIncomingShareRequest(nil) != nil {
		t.Fatal("nil items must produce nil request")
	}
	if newIncomingShareRequest([]mobile.SharedItem{{Text: "   ", Subject: "  "}}) != nil {
		t.Fatal("blank items must produce nil request")
	}

	// Subject + Text joins with a newline unless Text already starts with Subject.
	req := newIncomingShareRequest([]mobile.SharedItem{
		{Subject: "Article Title", Text: "https://example.org/post", MIME: "text/plain"},
	})
	if req == nil || req.Text != "Article Title\nhttps://example.org/post" || len(req.Files) != 0 {
		t.Fatalf("subject+text = %+v", req)
	}

	dup := newIncomingShareRequest([]mobile.SharedItem{
		{Subject: "Same", Text: "Same"},
	})
	if dup == nil || dup.Text != "Same" {
		t.Fatalf("duplicate subject/text = %+v", dup)
	}

	// File + text creates a Temporary core.File with inferred MIME and size.
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(imgPath, []byte("fake-png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	mixed := newIncomingShareRequest([]mobile.SharedItem{
		{Text: "Look at this"},
		{Path: imgPath, Name: "photo.png", MIME: "image/png"},
	})
	if mixed == nil || mixed.Text != "Look at this" || len(mixed.Files) != 1 {
		t.Fatalf("mixed = %+v", mixed)
	}
	f := mixed.Files[0]
	if f.Path != imgPath || f.Name != "photo.png" || f.MIME != "image/png" || f.Size != 14 || !f.Temporary {
		t.Fatalf("file = %+v", f)
	}
	if !mixed.allImages() {
		t.Fatal("allImages must be true for image/png")
	}
}

func TestIncomingShareTextAndFilePopulatesComposer(t *testing.T) {
	a, app := newForwardTestApp(t)
	a.saveComposerDraft(composerTarget{Room: "!there:example.org"}, mxrich.MarkdownDraft("Existing draft"))

	tmpPath := filepath.Join(t.TempDir(), "shared.png")
	if err := os.WriteFile(tmpPath, []byte("png-data"), 0o600); err != nil {
		t.Fatal(err)
	}

	app.ReceiveShare(
		mobile.SharedItem{Subject: "Photo Title", Text: "https://example.org/photo", MIME: "text/plain"},
		mobile.SharedItem{Path: tmpPath, Name: "shared.png", MIME: "image/png"},
	)

	waitUntil(t, app, "share dialog room list", func() bool {
		return app.Exists("id:share-room-list >> text:There")
	})

	requireTexts(t, app, "Share to", "Here", "#there:example.org")
	app.Find("id:share-incoming-preview >> id:preview-inline-thumb")
	app.Find("id:share-incoming-preview >> text:Photo Title")
	for _, hidden := range []string{"Locked", "Some Space"} {
		if app.Exists("id:share-room-list >> text:" + hidden) {
			t.Fatalf("%q must not be listed", hidden)
		}
	}
	if !app.Find("label:Share").Props.Disabled {
		t.Fatal("Share must be disabled before a room is picked")
	}

	// Selecting a room does not apply yet.
	app.Press("id:share-room-list >> label:There")
	app.Advance(0)
	if a.selectedRoom.Get() != "!here:example.org" {
		t.Fatalf("selecting a room switched to %q before pressing Share", a.selectedRoom.Get())
	}

	// Confirming stages text and file in the target room's composer without sending.
	app.Press("label:Share")
	app.Advance(0)

	if a.hasModal("incoming-share") {
		t.Fatal("dialog must close after confirming Share")
	}
	if a.selectedRoom.Get() != "!there:example.org" {
		t.Fatalf("selected room = %q, want !there:example.org", a.selectedRoom.Get())
	}
	wantDraft := "Existing draft\nPhoto Title\nhttps://example.org/photo"
	if got := a.composer.markdown(); got != wantDraft {
		t.Fatalf("composer text = %q, want %q", got, wantDraft)
	}
	var uploads []pendingUpload
	for _, u := range a.uploads.Items() {
		if u.RoomID == "!there:example.org" {
			uploads = append(uploads, u)
		}
	}
	if len(uploads) != 1 {
		t.Fatalf("queued uploads = %d, want 1", len(uploads))
	}
	if uploads[0].Filename != "shared.png" || uploads[0].Path != tmpPath || !uploads[0].Temporary {
		t.Fatalf("queued upload = %+v", uploads[0])
	}
	// Temp file must still exist because ownership transferred to enqueueUploads.
	if _, err := os.Stat(tmpPath); err != nil {
		t.Fatalf("temp file must remain until upload finishes/discards: %v", err)
	}
}

func TestIncomingShareCancelCleansUpTempFiles(t *testing.T) {
	a, app := newForwardTestApp(t)

	tmpPath := filepath.Join(t.TempDir(), "cancel.txt")
	if err := os.WriteFile(tmpPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	app.ReceiveShare(
		mobile.SharedItem{Path: tmpPath, Name: "cancel.txt", MIME: "text/plain"},
	)
	waitUntil(t, app, "share dialog", func() bool {
		return app.Exists("id:share-room-list >> text:There")
	})

	app.Press("label:Cancel")
	app.Advance(0)

	if a.hasModal("incoming-share") {
		t.Fatal("Cancel must close the share dialog")
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("cancelling share must remove temp file, stat err = %v", err)
	}
}

func TestIncomingShareDeferredDuringStartup(t *testing.T) {
	store := state.NewStore()
	store.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms["!there:example.org"] = &state.Room{
			ID: "!there:example.org", Name: "There", Abbr: "T",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), store)
	a.SetStartupPending()
	a.forwardSendableFn = func(_ context.Context, _ id.RoomID, _ []string) bool { return true }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	app.ReceiveShare(mobile.SharedItem{Text: "hello from cold launch", MIME: "text/plain"})
	app.Advance(0)
	if a.hasModal("incoming-share") {
		t.Fatal("share dialog must wait while startup is pending")
	}

	a.SetStartupReady()
	waitUntil(t, app, "share dialog after startup", func() bool {
		return app.Exists("id:share-room-list >> text:There")
	})
	requireTexts(t, app, "Share to", "hello from cold launch")
}

func TestIncomingShareSignedOutCleansUpAndToasts(t *testing.T) {
	store := state.NewStore()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), store)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)

	tmpPath := filepath.Join(t.TempDir(), "signedout.txt")
	if err := os.WriteFile(tmpPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	app.ReceiveShare(
		mobile.SharedItem{Path: tmpPath, Name: "signedout.txt", MIME: "text/plain"},
	)
	app.Advance(0)

	if a.hasModal("incoming-share") {
		t.Fatal("share dialog must not open while signed out")
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatalf("signed-out share must remove temp file, stat err = %v", err)
	}
	waitUntil(t, app, "sign-in toast", func() bool {
		return app.Exists("text:Sign in to share to a room")
	})
}
