// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestForwardsAreNotEditable(t *testing.T) {
	self := id.UserID("@me:x.org")
	m := &state.Message{EventID: "$m", Sender: self, MsgType: string(event.MsgText), Body: "hi"}
	if !messageEditableBy(m, self) {
		t.Fatal("own text message must be editable")
	}
	m.Forward = &state.Forward{Sender: self}
	if messageEditableBy(m, self) {
		t.Fatal("own forward must not be editable, even of an own message")
	}
}

func TestForwardedEmoteActor(t *testing.T) {
	en := locales.In("en")
	m := &state.Message{RoomID: "!here:x.org", Sender: "@bob:x.org", SenderName: "Bob", MsgType: string(event.MsgEmote), Body: "waves"}
	if got := messageEmoteActor(en, m); got != (emoteActor{UserID: "@bob:x.org", Name: "Bob"}) {
		t.Fatalf("own emote actor = %+v, want the sender", got)
	}
	m.Forward = &state.Forward{Sender: "@alice:x.org", SenderName: "Alice", RoomID: "!src:x.org"}
	actor := messageEmoteActor(en, m)
	if actor != (emoteActor{UserID: "@alice:x.org", Name: "Alice", RoomID: "!src:x.org"}) {
		t.Fatalf("forwarded emote actor = %+v, want the original sender", actor)
	}
	doc := emoteDocument("* "+pillTokenA+" "+emoteActionToken, actor, plainTextLinksDocument(m.Body))
	want := []textview.Block{textview.Paragraph{Content: []textview.Inline{
		textview.Text{Text: "* "},
		textview.Custom{Name: "mx_emote_actor", Text: "Alice", Attributes: map[string]string{"user_id": "@alice:x.org", "room_id": "!src:x.org"}},
		textview.Text{Text: " "}, textview.Text{Text: "waves"},
	}}}
	if !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatalf("blocks = %#v", doc.Blocks)
	}

	m.Forward = &state.Forward{Sender: "@alice:x.org"}
	if got := messageEmoteActor(en, m); got.Name != "@alice:x.org" {
		t.Fatalf("forwarded emote actor without a name = %+v, want the user ID", got)
	}

	// Without a sender, a generic label that links to no one.
	m.Forward = &state.Forward{}
	actor = messageEmoteActor(en, m)
	doc = emoteDocument("* "+pillTokenA+" "+emoteActionToken, actor, plainTextLinksDocument(m.Body))
	want = []textview.Block{textview.Paragraph{Content: []textview.Inline{
		textview.Text{Text: "* "}, textview.Text{Text: "Sender"}, textview.Text{Text: " "}, textview.Text{Text: "waves"},
	}}}
	if !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatalf("blocks = %#v", doc.Blocks)
	}
}

func TestForwardedEmoteKeepsHeader(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!emote:x.org")
	bob := id.UserID("@bob:x.org")
	fw := &state.Forward{Sender: "@alice:x.org"}
	raw := []*state.Message{
		{EventID: "$a", RoomID: rid, Sender: bob, Timestamp: t0, MsgType: string(event.MsgEmote), Body: "x", Forward: fw},
		{EventID: "$b", RoomID: rid, Sender: bob, Timestamp: t0.Add(time.Second), MsgType: string(event.MsgText), Body: "x"},
	}
	if emoteReplacesHeader(raw[0]) {
		t.Fatal("a forwarded emote names someone else, so its row keeps the forwarder's header")
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	if m.Rows[1].Compact != true || m.Rows[1].GroupHead != 0 {
		t.Fatalf("row after a forwarded emote: compact=%v head=%d, want it grouped under the forward", m.Rows[1].Compact, m.Rows[1].GroupHead)
	}
	plain := chatRow{Kind: chatRowMessage, Msg: &state.Message{Sender: bob, MsgType: string(event.MsgEmote), Body: "x"}}
	forwarded := chatRow{Kind: chatRowMessage, Msg: raw[0]}
	if estimateChatRowHeight(forwarded, 600) <= estimateChatRowHeight(plain, 600) {
		t.Fatal("a forwarded emote's row carries a header, so it must estimate taller than a headerless emote")
	}
}

func TestMessageSnapshotsCompareForward(t *testing.T) {
	a := &state.Message{EventID: "$a", Forward: &state.Forward{Sender: "@alice:x.org"}}
	b := &state.Message{EventID: "$a", Forward: &state.Forward{Sender: "@alice:x.org", SenderName: "Alice"}}
	if messageSnapshotsEqual(a, b) {
		t.Fatal("a renamed forward sender must refresh the row")
	}
	b.Forward.SenderName = ""
	if !messageSnapshotsEqual(a, b) {
		t.Fatal("equal forwards must not refresh the row")
	}
}

func TestFormatForwardedEmotePreview(t *testing.T) {
	en, zh := locales.In("en"), locales.In("zh-Hans")
	p := state.MessagePreview{Kind: state.PreviewEmote, SenderName: "Bob", EmoteActorName: "Alice", Text: "waves", Forwarded: true}
	if sender, text := formatMessagePreview(en, p); sender != "Bob" || text != "* Alice waves" {
		t.Fatalf("preview = %q %q, want the forwarder and the original actor", sender, text)
	}
	p.EmoteActorName = ""
	if sender, text := formatMessagePreview(en, p); sender != "Bob" || text != "* Sender waves" {
		t.Fatalf("preview = %q %q, want the generic actor", sender, text)
	}
	if _, text := formatMessagePreview(zh, p); text != "* 发送者 waves" {
		t.Fatalf("zh preview = %q", text)
	}
	p.SenderName, p.SenderSelf = "", true
	if sender, _ := formatMessagePreview(en, p); sender != en.PreviewYou() {
		t.Fatalf("own forward preview sender = %q, want You", sender)
	}
}

func TestTimelineShowsForwardAttribution(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t,
		&state.Message{
			EventID: "$fwd", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0,
			MsgType: string(event.MsgText), Body: "Meeting starts at noon.",
			Forward: &state.Forward{
				Sender: "@alice:example.org", SenderName: "Alice",
				RoomID: "!source:example.org", RoomName: "Announcements", EventID: "$orig:example.org",
				OriginTS: t0.Add(-time.Hour),
			},
		},
		&state.Message{
			EventID: "$anon", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(time.Hour),
			MsgType: string(event.MsgText), Body: "No one to credit.", Forward: &state.Forward{},
		},
	)
	requireTexts(t, app, "Forwarded from", "Forwarded message", "Meeting starts at noon.")
	if n := len(app.Query("id:forward-attribution")); n != 2 {
		t.Fatalf("attribution lines = %d, want one per forward", n)
	}
	if n := len(app.Query("id:forward-room-pill")); n != 1 {
		t.Fatalf("room pills = %d, want one for the forward that names its room", n)
	}
	if n := len(app.Query("id:forward-jump")); n != 1 {
		t.Fatalf("jump buttons = %d, want one for the forward that names its event", n)
	}
	app.Press("id:forward-sender-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("forward sender pill opened details for %q", got)
	}
}

func TestTimelineSameRoomForwardHidesRoomPill(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	_, app := newUserPillTimelineApp(t,
		&state.Message{
			EventID: "$self", Sender: "@me:example.org", SenderName: "Me", Timestamp: t0,
			MsgType: string(event.MsgText), Body: "Back again.",
			Forward: &state.Forward{
				Sender: "@me:example.org", SenderName: "Me",
				RoomID: "!pills:example.org", RoomName: "Pills", EventID: "$here-orig",
				OriginTS: t0.Add(-time.Hour),
			},
		},
		&state.Message{
			EventID: "$cross", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(time.Hour),
			MsgType: string(event.MsgText), Body: "Seen elsewhere.",
			Forward: &state.Forward{
				Sender: "@alice:example.org", SenderName: "Alice",
				RoomID: "!source:example.org", RoomName: "Announcements", EventID: "$there-orig",
			},
		},
		&state.Message{
			EventID: "$nosender", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(2 * time.Hour),
			MsgType: string(event.MsgText), Body: "Uncredited.",
			Forward: &state.Forward{
				RoomID: "!pills:example.org", RoomName: "Pills", EventID: "$anon-orig",
			},
		},
	)
	requireTexts(t, app, "Forwarded from", "Forwarded message", "Back again.", "Seen elsewhere.", "Uncredited.")
	if n := len(app.Query("id:forward-attribution")); n != 3 {
		t.Fatalf("attribution lines = %d, want one per forward", n)
	}
	if n := len(app.Query("id:forward-room-pill")); n != 1 {
		t.Fatalf("room pills = %d, want one only for the cross-room forward", n)
	}
	if n := len(app.Query("id:forward-jump")); n != 3 {
		t.Fatalf("jump buttons = %d, want one per forward that names its event", n)
	}
	// The header names the current room, so look for the room only
	// where the attribution sentence would put it.
	texts := app.Texts()
	for i, s := range texts {
		if s == "in" && i+1 < len(texts) && texts[i+1] == "Pills" {
			t.Fatalf("same-room forward must not name the source room, texts = %v", texts)
		}
	}
}

func TestTimelineDMForwardOmitsSourceRoom(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t)
	dm := id.RoomID("!dm:example.org")
	a.store.WithLock(func(s *state.Store) {
		s.Rooms[dm] = &state.Room{ID: dm, Name: "Alice", DMUserID: "@alice:example.org"}
		rid := id.RoomID("!pills:example.org")
		s.Timelines[rid] = []*state.Message{{
			RoomID: rid, EventID: "$fromdm", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0,
			MsgType: string(event.MsgText), Body: "From a DM.",
			Forward: &state.Forward{Sender: "@alice:example.org", SenderName: "Alice", RoomID: dm, RoomName: "Alice", EventID: "$dm-orig"},
		}}
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	requireTexts(t, app, "Forwarded from", "From a DM.")
	if app.Exists("id:forward-room-pill") {
		t.Fatal("a forward from a DM must not name the DM as a room")
	}
	if !app.Exists("id:forward-jump") {
		t.Fatal("a forward from a DM must still jump to the original message")
	}
}

func TestEstimateChatRowHeightForward(t *testing.T) {
	m := &state.Message{Sender: "@bob:x.org", MsgType: string(event.MsgText), Body: "hi"}
	plain := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: m}, 600)
	fw := *m
	fw.Forward = &state.Forward{}
	if got := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: &fw}, 600); got != plain+forwardRowHeight {
		t.Fatalf("forward estimate = %v, want %v plus the attribution line", got, plain)
	}
}

func TestForwardJumpUnjoinedPrivateStaysAndShowsToast(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t)
	curRoom := id.RoomID("!pills:example.org")
	unjoined := id.RoomID("!private:example.org")
	a.eventContextPreviewFn = func(context.Context, id.RoomID, id.EventID) (*matrix.HistoryPreview, error) {
		return nil, matrix.ErrHistoryPreviewDenied
	}
	a.store.WithLock(func(s *state.Store) {
		s.Timelines[curRoom] = []*state.Message{{
			RoomID: curRoom, EventID: "$fw-priv", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0,
			MsgType: string(event.MsgText), Body: "Secret forward.",
			Forward: &state.Forward{Sender: "@alice:example.org", SenderName: "Alice", RoomID: unjoined, RoomName: "Secret", EventID: "$orig"},
		}}
		s.TimelineRev[curRoom]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	app.Press("id:forward-jump")
	waitUntil(t, app, "cannot-view toast", func() bool {
		return app.Exists("text:Original message cannot be viewed")
	})
	if got := a.selectedRoom.Get(); got != curRoom {
		t.Fatalf("selectedRoom = %s, want %s (must not navigate to blank unjoined room)", got, curRoom)
	}
	if a.previewFor(unjoined) != nil {
		t.Fatal("denied forward jump must not open a preview")
	}
}

func TestForwardJumpUnjoinedWorldReadableOpensPreviewAtEvent(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t)
	curRoom := id.RoomID("!pills:example.org")
	pubRoom := id.RoomID("!public:example.org")
	a.eventContextPreviewFn = func(_ context.Context, rid id.RoomID, eid id.EventID) (*matrix.HistoryPreview, error) {
		if rid != pubRoom || eid != "$orig" {
			t.Errorf("eventContextPreviewFn(%s, %s)", rid, eid)
		}
		return &matrix.HistoryPreview{
			Messages: []*state.Message{
				{RoomID: pubRoom, EventID: "$before", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0, MsgType: string(event.MsgText), Body: "Earlier message"},
				{RoomID: pubRoom, EventID: "$orig", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Minute), MsgType: string(event.MsgText), Body: "Original public message"},
			},
		}, nil
	}
	a.store.WithLock(func(s *state.Store) {
		s.Timelines[curRoom] = []*state.Message{{
			RoomID: curRoom, EventID: "$fw-pub", Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0,
			MsgType: string(event.MsgText), Body: "Public forward.",
			Forward: &state.Forward{Sender: "@alice:example.org", SenderName: "Alice", RoomID: pubRoom, RoomName: "Public Hall", EventID: "$orig"},
		}}
		s.TimelineRev[curRoom]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	app.Press("id:forward-jump")
	waitUntil(t, app, "preview opened at event", func() bool {
		return a.selectedRoom.Get() == pubRoom && a.previewFor(pubRoom) != nil && app.Exists("text:Original public message")
	})
	app.Find("id:preview-room-banner")
	if got := a.highlightedEvent.Get(); got != "$orig" {
		t.Fatalf("highlightedEvent = %s, want $orig", got)
	}
}
