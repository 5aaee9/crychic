// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestReplyPreviewFollowsLoadedTarget(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	base := time.Unix(1_700_000_000, 0)
	target := &state.Message{EventID: "$a", RoomID: rid, Sender: "@a:example.org", Timestamp: base, Body: "before"}
	reply := &state.Message{
		EventID: "$b", RoomID: rid, Sender: "@b:example.org", Timestamp: base.Add(time.Second), Body: "re",
		ReplyTo: &state.ReplyRef{EventID: "$a", Sender: "@a:example.org", Snippet: "before", Resolved: true},
	}
	raw := []*state.Message{target, reply}
	replySnap := func() chatRowSnapshot {
		m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
		return snapshotChatRow(m.Rows[m.EventToRow["$b"]])
	}

	before := replySnap()
	target.Body = "after"
	target.IsEdited = true
	edited := replySnap()
	if got := edited.Msg.ReplyTo.Snippet; got != "after" {
		t.Fatalf("reply snippet after edit = %q, want %q", got, "after")
	}
	if chatRowSnapshotEqual(before, edited) {
		t.Fatal("editing the replied-to message does not change the reply row snapshot")
	}
	if reply.ReplyTo.Snippet != "before" {
		t.Fatal("building the model rewrote the stored reply")
	}

	target.IsRedacted = true
	target.Body = ""
	if got := replySnap().Msg.ReplyTo; !got.IsRedacted || got.Snippet != "" {
		t.Fatalf("reply after redaction = %+v, want redacted without snippet", got)
	}

	raw = []*state.Message{reply}
	if got := replySnap().Msg.ReplyTo.Snippet; got != "before" {
		t.Fatalf("reply snippet without loaded target = %q, want the stored %q", got, "before")
	}
}

func TestComposerReplyPreviewFollowsActiveTimeline(t *testing.T) {
	const roomID = id.RoomID("!room:example.org")
	a := &App{store: state.NewStore()}
	ref := &state.ReplyRef{EventID: "$target", Snippet: "stored"}
	var preview *state.ReplyRef
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.activeRoomTimelineRev = core.NewSignal(cx, uint64(0))
		cx.Effect(func() { preview = a.composerReplyRef(roomID, ref) })
		return core.View{}
	})
	ui.Settle()
	if preview != ref {
		t.Fatalf("missing target did not keep the stored reply: %+v", preview)
	}
	a.store.WithRoomLock(roomID, state.DomainTimeline, func(st *state.Store) {
		st.Timelines[roomID] = []*state.Message{{EventID: ref.EventID, Body: "live"}}
		st.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{Messages: []*state.Message{{EventID: ref.EventID, Body: "focused"}}})
	})
	a.activeRoomTimelineRev.Set(1)
	ui.Settle()
	if preview.Snippet != "focused" {
		t.Fatalf("focused preview = %+v", preview)
	}
	a.store.WithRoomLock(roomID, state.DomainTimeline, func(st *state.Store) { st.ClearFocusedTimelineLocked(roomID) })
	a.activeRoomTimelineRev.Set(2)
	ui.Settle()
	if preview.Snippet != "live" || ref.Snippet != "stored" {
		t.Fatalf("live preview = %+v, stored reply = %+v", preview, ref)
	}
}

func TestComposerReplyPreviewSkipsReactionAndReceiptCopies(t *testing.T) {
	const roomID = id.RoomID("!room:example.org")
	a := &App{store: state.NewStore()}
	ref := &state.ReplyRef{EventID: "$target", Snippet: "stored"}
	target := &state.Message{RoomID: roomID, EventID: ref.EventID, Body: "live"}
	a.store.Timelines[roomID] = []*state.Message{target}
	preview := func() {
		if got := a.composerReplyRef(roomID, ref); got.Snippet != "live" {
			t.Fatalf("reply preview = %+v", got)
		}
	}
	plain := testing.AllocsPerRun(100, preview)
	target.Reactions = []state.Reaction{{Key: "x", Count: 1}}
	target.Receipts = []state.Receipt{{UserID: "@alice:example.org"}}
	if got := testing.AllocsPerRun(100, preview); got > plain {
		t.Fatalf("allocations with reactions and receipts = %v, plain = %v", got, plain)
	}
}

func TestReplyAndEditIndicatorsRenderRichText(t *testing.T) {
	rid := id.RoomID("!richreply:example.org")
	now := time.Now()
	orig := &state.Message{
		EventID:       "$orig",
		RoomID:        rid,
		Sender:        "@me:example.org",
		SenderName:    "Me",
		SenderAbbr:    "M",
		MsgType:       string(event.MsgText),
		Body:          "Hello **world** :spin:",
		FormattedBody: `<p>Hello <strong>world</strong> <img data-mx-emoticon height="32" src="mxc://example.org/spin" alt=":spin:" title="spin"/></p>`,
		Timestamp:     now.Add(-2 * time.Minute),
	}
	reply := &state.Message{
		EventID:    "$reply",
		RoomID:     rid,
		Sender:     "@bob:example.org",
		SenderName: "Bob",
		SenderAbbr: "B",
		MsgType:    string(event.MsgText),
		Body:       "nice",
		ReplyTo:    state.ReplyRefFromMessage(orig),
		Timestamp:  now.Add(-time.Minute),
	}
	if reply.ReplyTo.FormattedBody == "" {
		t.Fatal("expected ReplyRefFromMessage to preserve FormattedBody")
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "RichReply"}
		s.Timelines[rid] = []*state.Message{orig, reply}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.selectRoom(rid)
	app.Settle()

	// 1. Reply quote in timeline renders custom emoticon attachment + formatted text (not raw Markdown).
	app.Find(`label:"Jump to replied message" >> label:":spin:"`)

	// 2. Composer reply banner renders rich text + custom emoticon attachment.
	a.startReplyToMessage(a.composer, orig)
	app.Settle()
	if got := a.composer.replyTo.Get(); got == nil || got.FormattedBody == "" {
		t.Fatalf("composer replyTo = %+v, want FormattedBody populated", got)
	}
	if n := len(app.Query(`label:"Jump to replied message" >> label:":spin:"`)); n < 2 {
		t.Fatalf("expected custom emoticon in both timeline reply and composer reply banner, found %d", n)
	}

	// 3. Composer editing banner renders rich text + custom emoticon attachment.
	a.startEditMessage(a.composer, orig)
	app.Settle()
	if got := a.composer.editing.Get(); got == nil || got.OrigFormattedBody == "" {
		t.Fatalf("composer editing = %+v, want OrigFormattedBody populated", got)
	}
	app.Find(`label:"Jump to edited message" >> label:":spin:"`)
}

func TestNavigationPillsHideWhileReplyingOrEditingWithKeyboard(t *testing.T) {
	a, app, _, _, msgs := newJumpBackTestApp(t, 60, 420, 760, nil)
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	if len(app.Query("id:chat-new-messages-pill")) == 0 {
		t.Fatal("expected Go to bottom pill when scrolled away from bottom")
	}

	// Opening the system keyboard alone keeps the navigation pill visible.
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", KeyboardHeight: 280}
	app.SetEnvironment(env)
	app.Advance(0)
	if len(app.Query("id:chat-new-messages-pill")) == 0 {
		t.Fatal("expected Go to bottom pill to stay visible when keyboard is open without reply/edit")
	}

	// Replying while the keyboard is open hides the navigation pills.
	a.startReplyToMessage(a.composer, msgs[5])
	app.Advance(motionPopover + 20*time.Millisecond)
	if len(app.Query("id:chat-new-messages-pill")) != 0 {
		t.Fatal("expected navigation pill to hide while replying with keyboard open")
	}

	// Closing the keyboard brings the navigation pill back even while reply is active.
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Advance(0)
	if len(app.Query("id:chat-new-messages-pill")) == 0 {
		t.Fatal("expected navigation pill to return once keyboard closes")
	}

	// Editing while the keyboard is open also hides the navigation pills.
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(&state.EditRef{EventID: msgs[5].EventID, RoomID: msgs[5].RoomID, OrigBody: msgs[5].Body})
	env.KeyboardHeight = 280
	app.SetEnvironment(env)
	app.Advance(motionPopover + 20*time.Millisecond)
	if len(app.Query("id:chat-new-messages-pill")) != 0 {
		t.Fatal("expected navigation pill to hide while editing with keyboard open")
	}

	// Clearing the edit target restores the navigation pill.
	a.composer.editing.Set(nil)
	app.Advance(0)
	if len(app.Query("id:chat-new-messages-pill")) == 0 {
		t.Fatal("expected navigation pill to return once edit is cleared")
	}
}
