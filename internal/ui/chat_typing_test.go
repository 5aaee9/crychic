// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// SyncFromStore reads chatRevSignal even when the timeline stamp is unchanged.
type typingSyncProbe struct {
	chatHost
	reads int
}

func (p *typingSyncProbe) chatRevSignal() *core.Signal[uint64] {
	p.reads++
	return p.chatHost.chatRevSignal()
}

func TestTypingUpdatesOnlySelectedRoomStrip(t *testing.T) {
	const rid = id.RoomID("!typing:example.org")
	a, st, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 30)
	})
	a.selectRoom(rid)
	app.Settle()
	probe := &typingSyncProbe{chatHost: a.chatView.host}
	a.chatView.host = probe
	rev := a.rev.GetUntracked()
	st.WithLock(func(s *state.Store) { s.Typing[rid] = []string{"Alice"} })
	a.notifyTyping("!other:example.org")
	app.Advance(0)
	if app.Exists("id:chat-typing-strip") {
		t.Fatal("another room's typing update refreshed the selected room")
	}
	a.notifyTyping(rid)
	app.Advance(0)
	if !app.Exists("text:" + locales.ChatTypingOne(a.rootCx, "Alice")) {
		t.Fatal("typing update did not show Alice")
	}
	st.WithLock(func(s *state.Store) { s.Typing[rid] = []string{"Carol"} })
	a.notifyTyping(rid)
	app.Advance(0)
	if !app.Exists("text:" + locales.ChatTypingOne(a.rootCx, "Carol")) {
		t.Fatal("mounted typing strip did not update")
	}
	if got := a.rev.GetUntracked(); got != rev || probe.reads != 0 {
		t.Fatalf("typing changed timeline dependencies: rev %d -> %d, chatRevSignal reads %d", rev, got, probe.reads)
	}
}

func TestMobileReopenWhileTypingKeepsBottom(t *testing.T) {
	const rid = id.RoomID("!reopen:example.org")
	a, st, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		msgs := openTestMessages(rid, 60)
		msgs[len(msgs)-1].Body = "Newest message"
		s.Timelines[rid] = msgs
		s.Typing[rid] = []string{"Alice"}
	})
	bottom := func() core.Points {
		t.Helper()
		if !a.chatView.IsRestored() || !a.chatView.IsFollowingBottom() || a.chatView.IsAwayFromBottom() {
			t.Fatal("timeline did not restore bottom follow")
		}
		last := app.Find("text:Newest message").WindowFrame()
		strip := app.Find("id:chat-typing-strip").WindowFrame()
		y := last.Origin.Y + last.Size.Height
		if y > strip.Origin.Y {
			t.Fatalf("newest message overlaps typing strip: message=%v strip=%v", last, strip)
		}
		return y
	}
	a.selectRoom(rid)
	app.Advance(motionNav + motionQuick)
	before := bottom()
	app.Back()
	app.Advance(motionNav + motionQuick)
	if a.selectedRoom.GetUntracked() != "" || a.activePane.GetUntracked() != paneRooms {
		t.Fatal("back did not return to room list")
	}
	a.selectRoom(rid)
	st.WithLock(func(s *state.Store) { s.Typing[rid] = []string{"Carol"} })
	a.notifyTyping(rid)
	app.Advance(motionNav + motionQuick)
	if !app.Exists("text:" + locales.ChatTypingOne(a.rootCx, "Carol")) {
		t.Fatal("reopened room did not show current typing state")
	}
	if after := bottom(); after < before-1 || after > before+1 {
		t.Fatalf("newest message moved on reopen: before=%v after=%v", before, after)
	}
}
