// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestThreadFollowsRepliesOnlyAtEnd(t *testing.T) {
	a, app, store, room, messages := newJumpBackTestApp(t, 1, 1300, 760, nil)
	root := messages[0]
	appendReplies := func(start, count int) {
		store.WithLock(func(s *state.Store) {
			if start == 0 {
				s.OpenThreadLocked(room, root.EventID).HistoryStart = state.HistoryReached
			}
			for i := start; i < start+count; i++ {
				s.UpsertThreadMessageLocked(room, &state.Message{
					RoomID: room, ThreadRoot: root.EventID, EventID: id.EventID(fmt.Sprintf("$reply%d", i)),
					Sender: "@alice:example.org", Body: fmt.Sprintf("Reply %d", i), Timestamp: root.Timestamp.Add(time.Duration(i+1) * time.Minute),
				})
			}
		})
		a.NotifyStateChanged()
		app.Advance(time.Second)
	}
	appendReplies(0, 40)
	a.openThread(room, root.EventID)
	app.Advance(time.Second)
	const scroll = "id:thread-timeline-scroll"
	offset := func() core.Points { return app.Find(scroll).Offset.Y }
	initial := offset()
	if initial <= 0 || !app.Exists("text:Reply 39") {
		t.Fatalf("thread opened away from the end at %v", initial)
	}
	appendReplies(40, 12)
	if offset() <= initial || !app.Exists("text:Reply 51") {
		t.Fatalf("did not follow replies: %v -> %v", initial, offset())
	}
	app.Scroll(scroll, -400)
	app.Advance(time.Second)
	reading := offset()
	appendReplies(52, 12)
	if offset() != reading {
		t.Fatalf("replies moved reading position: %v -> %v", reading, offset())
	}
}

func TestThreadUploadsStayInTheirThread(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	rid := id.RoomID("!r:example.org")
	nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	a.uploads.Replace([]pendingUpload{
		{ID: 1, RoomID: rid, Status: uploadDone},
		{ID: 2, RoomID: rid, Thread: "$root", Status: uploadActive},
	})
	if total, active, _ := a.roomUploadReadiness(composerTarget{Room: rid}); total != 1 || active != 0 {
		t.Fatalf("main uploads = %d total, %d active; want 1, 0", total, active)
	}
	if total, active, _ := a.roomUploadReadiness(composerTarget{Room: rid, Thread: "$root"}); total != 1 || active != 1 {
		t.Fatalf("thread uploads = %d total, %d active; want 1, 1", total, active)
	}
}

func TestLastEditableMessageInThread(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	me := id.UserID("@me:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = me
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$main", RoomID: rid, Sender: me, Body: "main"})
		s.OpenThreadLocked(rid, "$root")
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$reply", RoomID: rid, Sender: me, ThreadRoot: "$root", Body: "reply"})
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	if m := a.lastEditableMessage(rid, ""); m == nil || m.EventID != "$main" {
		t.Fatalf("main composer edits %v, want $main", m)
	}
	if m := a.lastEditableMessage(rid, "$root"); m == nil || m.EventID != "$reply" {
		t.Fatalf("thread composer edits %v, want $reply", m)
	}
}
