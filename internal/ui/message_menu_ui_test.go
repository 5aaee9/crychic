// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestMessageContextMenuSplitRowsAndAdaptiveSubmenu(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!menutest:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "MenuRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    string(event.MsgText),
			Body:       "Normal message",
			Timestamp:  t0,
		})
		red := &state.Message{
			EventID:    "$m2",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			MsgType:    string(event.MsgText),
			Body:       "Gone",
			Timestamp:  t0.Add(time.Minute),
		}
		red.MarkRedacted("@me:example.org", "Me", "")
		s.UpsertMessageLocked(rid, red)
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~fail1",
			TransactionID: "txn1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Me",
			MsgType:       string(event.MsgText),
			Body:          "Failed text",
			IsPending:     true,
			SendError:     "network error",
			Timestamp:     t0.Add(2 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Split rows place Reply|Reply in Thread and Forward|Select on the same horizontal row.
	app.RightClick("text:Normal message")
	app.Advance(0)
	reply := app.Find("role:menu >> label:Reply")
	thread := app.Find("role:menu >> label:Reply in Thread")
	if reply.Bounds().Origin.Y != thread.Bounds().Origin.Y {
		t.Fatalf("expected Reply and Reply in Thread on the same row, got Y=%v and Y=%v", reply.Bounds().Origin.Y, thread.Bounds().Origin.Y)
	}
	fwd := app.Find("role:menu >> label:Forward")
	sel := app.Find("role:menu >> label:Select")
	if fwd.Bounds().Origin.Y != sel.Bounds().Origin.Y {
		t.Fatalf("expected Forward and Select on the same row, got Y=%v and Y=%v", fwd.Bounds().Origin.Y, sel.Bounds().Origin.Y)
	}
	// Clicking Select enters multi-select mode.
	app.Press("role:menu >> label:Select")
	app.Advance(0)
	if !a.hasSelectedMessages() || !a.isMessageSelected("$m1") {
		t.Fatalf("expected Select split button to select $m1")
	}
	a.clearMessageSelection()
	app.Advance(0)

	// Redacted message has only 1 item in More (Copy Message Link), so More flattens directly to top level.
	app.RightClick("text:deleted")
	app.Advance(0)
	if app.Exists("role:menu >> label:More") {
		t.Fatalf("expected single-item More submenu to flatten instead of showing More")
	}
	app.Find("role:menu >> label:Copy Message Link")
	app.Key("escape")
	app.Advance(0)

	// Failed message hides the 2x5 quick reaction bar and shows only Retry/Cancel/Copy.
	app.RightClick("text:Failed text")
	app.Advance(0)
	if app.Exists("role:menu >> text:👍") {
		t.Fatalf("expected failed message menu to hide quick reaction bar")
	}
	app.Find("role:menu >> label:Retry Send")
	app.Find("role:menu >> label:Cancel Send")
}

func TestGalleryAndAttachmentPaneUnifiedContextMenus(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!galmenu:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "GalleryRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$gal1",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			MsgType:    "dm.filament.gallery",
			Body:       "Album",
			Timestamp:  t0,
			Gallery: []state.MediaItem{
				{Type: event.MsgImage, Body: "one.png", Filename: "one.png", MXC: "mxc://example.org/one", Width: 300, Height: 200},
				{Type: event.MsgFile, Body: "doc.pdf", Filename: "doc.pdf", MXC: "mxc://example.org/doc", Size: 1024},
			},
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	app.Advance(0)

	// Right-clicking an inline gallery photo opens the unified message menu (reactions + parent actions + media actions).
	app.RightClick("id:chat-timeline-scroll >> label:View image")
	app.Advance(0)
	app.Find("role:menu >> text:👍")
	app.Find("role:menu >> label:Reply")
	app.Find("role:menu >> label:Forward")
	app.Find("role:menu >> label:Select")
	copyImg := app.Find("role:menu >> label:Copy Image")
	dl := app.Find("role:menu >> label:Download")
	if copyImg.Bounds().Origin.Y != dl.Bounds().Origin.Y {
		t.Fatalf("expected Copy Image and Download on the same split row, got Y=%v and Y=%v", copyImg.Bounds().Origin.Y, dl.Bounds().Origin.Y)
	}
	app.Hover("role:menu >> label:Media")
	app.Advance(0)
	app.Find("label:View Image")
	app.Find("label:Save As…")
	app.Find("label:Copy File Name")
	app.Find("role:menu >> label:Delete")
	app.Key("escape")
	app.Advance(0)
	app.Key("escape")
	app.Settle()

	// Right-clicking an item in the Attachments pane omits message reactions/delete and offers Jump to Message.
	a.rightPane.Set("attachments")
	app.Settle()
	app.RightClick("label:View image >> nth=1")
	app.Advance(0)
	if app.Exists("role:menu >> text:👍") || app.Exists("role:menu >> label:Delete") {
		t.Fatalf("expected attachment pane context menu to omit reactions and Delete")
	}
	app.Find("role:menu >> label:Copy Image")
	app.Find("role:menu >> label:Download")
	app.Press("role:menu >> label:Jump to Message")
	app.Advance(0)
	if got := a.highlightedEvent.Get(); got != "$gal1" {
		t.Fatalf("expected Jump to Message to highlight $gal1, got %q", got)
	}
}
