// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

type composerSendCall struct {
	room    id.RoomID
	gallery matrix.Gallery
	media   *media.UploadedMedia
	text    string
	rel     matrix.Relation
}

type composerRecorder struct {
	calls   chan composerSendCall
	results chan error
}

func (*composerRecorder) SendSticker(context.Context, id.RoomID, state.CustomEmoji, *matrix.ImageSourcePackRef, matrix.Relation) error {
	return nil
}

func (r *composerRecorder) SendGallery(_ context.Context, room id.RoomID, gallery matrix.Gallery) error {
	r.calls <- composerSendCall{room: room, gallery: gallery}
	select {
	case err := <-r.results:
		return err
	case <-time.After(3 * time.Second):
		return context.DeadlineExceeded
	}
}

func (r *composerRecorder) SendMedia(_ context.Context, room id.RoomID, media *media.UploadedMedia, caption mxrich.Draft, _ bool, rel matrix.Relation) error {
	r.calls <- composerSendCall{room: room, media: media, text: caption.MarkdownText(), rel: rel}
	return nil
}
func (r *composerRecorder) SendText(_ context.Context, room id.RoomID, draft mxrich.Draft, rel matrix.Relation, _ bool, _ []*event.BeeperLinkPreview) error {
	r.calls <- composerSendCall{room: room, text: draft.MarkdownText(), rel: rel}
	return nil
}

func (r *composerRecorder) next(t *testing.T) composerSendCall {
	t.Helper()
	select {
	case call := <-r.calls:
		return call
	case <-time.After(uiWaitLimit):
		t.Fatal("no message sent")
		return composerSendCall{}
	}
}

func addReadyFile(a *App, target composerTarget, name string) pendingUpload {
	a.ulNextID++
	media := &media.UploadedMedia{Content: &event.MessageEventContent{MsgType: event.MsgFile, Body: name, URL: id.ContentURIString("mxc://ex/" + name)}}
	upload := pendingUpload{ID: a.ulNextID, AccountID: a.activeAccountKey(), RoomID: target.Room, Thread: target.Thread, Filename: name, Status: uploadDone, Uploaded: media}
	a.uploads.Set(upload)
	return upload
}

func newGalleryComposer(t *testing.T) (*App, *nsgotest.App, *composerRecorder, composerTarget) {
	t.Helper()
	a, app := newMutualRoomsUITestApp(t, "en-US")
	r := &composerRecorder{calls: make(chan composerSendCall, 10), results: make(chan error, 3)}
	a.composerSendHook = r
	return a, app, r, a.composerTargetOf(a.composer)
}

func TestComposerGalleryRetry(t *testing.T) {
	a, app, rec, target := newGalleryComposer(t)
	first := addReadyFile(a, target, "one")
	first.Path, first.Temporary = filepath.Join(t.TempDir(), "one"), true
	a.uploads.Set(first)
	if err := os.WriteFile(first.Path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	second := addReadyFile(a, target, "two")
	reply := &state.ReplyRef{EventID: "$reply", Sender: "@alice:example.org"}
	a.composer.replyTo.Set(reply)
	app.Settle()
	app.Resize(380, 800)
	a.activePane.Set(paneChat)
	app.Settle()
	app.Press("label:Send as gallery")
	app.Type(composerEditorSel, "**trip**")
	app.Key("enter")
	call := rec.next(t)
	g := call.gallery
	if call.room != target.Room || len(g.Items) != 2 || g.Items[0] != first.Uploaded || g.Items[1] != second.Uploaded || g.Caption.MarkdownText() != "**trip**" || !g.Formatted || g.Relation.ReplyTo != reply {
		t.Fatalf("unexpected gallery: %+v", call)
	}
	app.Press("label:Send message")
	rec.results <- matrix.ErrGalleryTooLarge
	waitUntil(t, app, "oversize feedback", func() bool {
		return a.toastText.Get() == "Failed to send: Gallery too large. Remove some attachments or shorten the caption."
	})
	if len(rec.calls) != 0 || a.galleryMode(target) != gallerySelected || len(a.roomUploadIDs(target)) != 2 || a.composer.text.Get() != "**trip**" || a.composer.replyTo.Get() != reply {
		t.Fatal("duplicate send or rejected gallery consumed draft")
	}
	if _, err := os.Stat(first.Path); err != nil {
		t.Fatal(err)
	}
	app.Press("label:Send message")
	if len(rec.next(t).gallery.Items) != 2 {
		t.Fatal("retry split the gallery")
	}
	rec.results <- nil
	waitUntil(t, app, "gallery queued", func() bool { return len(a.roomUploadIDs(target)) == 0 })
	if a.galleryMode(target) != galleryOff || a.composer.text.Get() != "" || a.composer.replyTo.Get() != nil {
		t.Fatal("sent gallery not cleared")
	}
	if _, err := os.Stat(first.Path); !os.IsNotExist(err) {
		t.Fatalf("temporary file still exists: %v", err)
	}
}

func TestComposerGalleryOptInAndReset(t *testing.T) {
	a, app, rec, target := newGalleryComposer(t)
	one := addReadyFile(a, target, "one")
	app.Settle()
	if len(app.QueryMounted("label:Send as gallery")) != 0 {
		t.Fatal("single upload offered gallery")
	}
	a.composer.text.Set("caption")
	app.Press("label:Send message")
	if call := rec.next(t); call.media != one.Uploaded || call.text != "caption" {
		t.Fatalf("single upload: %+v", call)
	}
	first := addReadyFile(a, target, "first")
	second := addReadyFile(a, target, "second")
	app.Settle()
	app.Press("label:Send as gallery")
	a.removeUpload(second.ID)
	last := addReadyFile(a, target, "last")
	reply := &state.ReplyRef{EventID: "$reply"}
	a.composer.replyTo.Set(reply)
	a.composer.text.Set("separate")
	app.Settle()
	app.Press("label:Send message")
	if call := rec.next(t); call.media != first.Uploaded || call.rel.ReplyTo != reply || call.text != "" {
		t.Fatalf("first: %+v", call)
	}
	if call := rec.next(t); call.media != last.Uploaded || call.rel.ReplyTo != nil {
		t.Fatalf("last: %+v", call)
	}
	if call := rec.next(t); call.media != nil || call.text != "separate" || call.rel.ReplyTo != nil {
		t.Fatalf("separate caption: %+v", call)
	}
}

func TestComposerGalleryTargetAndNewDraft(t *testing.T) {
	a, app, rec, target := newGalleryComposer(t)
	addReadyFile(a, target, "one")
	addReadyFile(a, target, "two")
	app.Settle()
	app.Press("label:Send as gallery")
	a.openThread(target.Room, "$root")
	thread := a.composerTargetOf(a.threadComposer)
	addReadyFile(a, thread, "three")
	addReadyFile(a, thread, "four")
	if a.galleryMode(thread) != galleryOff {
		t.Fatal("main toggle leaked into thread")
	}
	a.setGalleryMode(thread, gallerySelected)
	a.sendComposer(a.rootCx, a.threadComposer, true, func(id.RoomID) {})
	call := rec.next(t)
	if call.gallery.Relation.Thread != "$root" || !call.gallery.Caption.IsBlank() || len(call.gallery.Items) != 2 || call.gallery.Items[0].Content.Body != "three" {
		t.Fatalf("thread: %+v", call)
	}
	a.closeThread()
	a.selectRoom("!r2:example.org")
	if a.galleryMode(a.composerTargetOf(a.composer)) != galleryOff {
		t.Fatal("toggle leaked into another room")
	}
	a.composer.text.Set("other room")
	rec.results <- nil
	waitUntil(t, app, "closed thread send", func() bool { return len(a.roomUploadIDs(thread)) == 0 })
	if a.composer.text.Get() != "other room" || a.galleryMode(target) != gallerySelected {
		t.Fatal("thread cleared the wrong draft")
	}
	a.selectRoom(target.Room)
	app.Settle()
	app.Press("label:Send message")
	if len(rec.next(t).gallery.Items) != 2 {
		t.Fatal("lost gallery after returning")
	}
	added := addReadyFile(a, target, "later")
	a.composer.text.Set("next message")
	rec.results <- nil
	waitUntil(t, app, "main gallery queued", func() bool { return a.galleryMode(target) == galleryOff })
	if left := a.roomUploadIDs(target); len(left) != 1 || left[0] != added.ID || a.composer.text.Get() != "next message" {
		t.Fatal("gallery completion discarded new input")
	}
}
