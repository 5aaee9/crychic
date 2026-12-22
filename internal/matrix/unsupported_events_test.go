// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestConvertEventUnsupportedAndFallbackText(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!unsup:example.org")
	s := &Service{
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}},
		}),
	}

	t.Run("unsupported non-state event without fallback", func(t *testing.T) {
		msg := s.convertEvent(&database.Event{
			ID:      "$poll1",
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Type:    "org.matrix.msc3381.poll.start",
			Content: []byte(`{"org.matrix.msc3381.poll.start":{"question":{"body":"Lunch?"}}}`),
		})
		if msg == nil {
			t.Fatal("convertEvent returned nil, want unsupported placeholder")
		}
		if msg.UnsupportedType != "org.matrix.msc3381.poll.start" || msg.Body != "" {
			t.Fatalf("got UnsupportedType=%q Body=%q, want org.matrix.msc3381.poll.start and empty body", msg.UnsupportedType, msg.Body)
		}
		if msg.AcceptsEdits() {
			t.Fatal("unsupported placeholder must not accept edits")
		}
		prev := BuildMessagePreview(msg, "@me:example.org", false)
		if prev.Kind != state.PreviewUnsupported || prev.Text != "org.matrix.msc3381.poll.start" {
			t.Fatalf("preview = %+v, want PreviewUnsupported with type", prev)
		}
	})

	t.Run("encrypted unsupported event", func(t *testing.T) {
		msg := s.convertEvent(&database.Event{
			ID:            "$enc_beacon",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			Type:          event.EventEncrypted.Type,
			DecryptedType: "org.matrix.msc3489.beacon_info",
			Decrypted:     []byte(`{"live":true}`),
		})
		if msg == nil || msg.UnsupportedType != "org.matrix.msc3489.beacon_info" {
			t.Fatalf("got %+v, want UnsupportedType=org.matrix.msc3489.beacon_info", msg)
		}
	})

	t.Run("spec text fallbacks render as text", func(t *testing.T) {
		cases := []struct {
			name    string
			evtType string
			content string
			want    string
		}{
			{
				name:    "top-level msc1767 text",
				evtType: "org.matrix.msc3381.poll.start",
				content: `{"org.matrix.msc1767.text":"Lunch?\n1. Pizza"}`,
				want:    "Lunch?\n1. Pizza",
			},
			{
				name:    "extensible m.text prefers text/plain",
				evtType: "m.poll.start",
				content: `{"m.text":[{"mimetype":"text/html","body":"<b>Hi</b>"},{"mimetype":"text/plain","body":"Hi"}]}`,
				want:    "Hi",
			},
			{
				name:    "msc1767 message array",
				evtType: "org.example.custom",
				content: `{"org.matrix.msc1767.message":[{"body":"Fallback line"}]}`,
				want:    "Fallback line",
			},
			{
				name:    "top-level body",
				evtType: "org.example.custom",
				content: `{"body":"Plain fallback"}`,
				want:    "Plain fallback",
			},
			{
				name:    "unknown msgtype with msc1767 fallback",
				evtType: event.EventMessage.Type,
				content: `{"msgtype":"org.example.card","org.matrix.msc1767.text":"Card summary"}`,
				want:    "Card summary",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				msg := s.convertEvent(&database.Event{
					ID:      id.EventID("$" + tc.name),
					RoomID:  rid,
					Sender:  "@alice:example.org",
					Type:    tc.evtType,
					Content: []byte(tc.content),
				})
				if msg == nil || msg.UnsupportedType != "" || msg.Body != tc.want {
					t.Fatalf("got %+v, want Body=%q UnsupportedType=\"\"", msg, tc.want)
				}
				prev := BuildMessagePreview(msg, "@me:example.org", false)
				if prev.Kind != state.PreviewText {
					t.Fatalf("preview = %+v, want PreviewText", prev)
				}
			})
		}
	})

	t.Run("unknown msgtype without body becomes unsupported", func(t *testing.T) {
		msg := s.convertEvent(&database.Event{
			ID:      "$badmsg",
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Type:    event.EventMessage.Type,
			Content: []byte(`{"msgtype":"org.example.widget","data":1}`),
		})
		if msg == nil || msg.UnsupportedType != "org.example.widget" {
			t.Fatalf("got %+v, want UnsupportedType=org.example.widget", msg)
		}
	})

	t.Run("redacted unsupported event stays redacted", func(t *testing.T) {
		msg := s.convertEvent(&database.Event{
			ID:         "$red_unsup",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			Type:       "m.poll.start",
			RedactedBy: "$red1",
			Unsigned:   []byte(`{"redacted_because":{"sender":"@alice:example.org"}}`),
		})
		if msg == nil || !msg.IsRedacted || msg.UnsupportedType != "" {
			t.Fatalf("got %+v, want redacted without UnsupportedType", msg)
		}
	})

	t.Run("hidden non-timeline events stay nil", func(t *testing.T) {
		hidden := []struct {
			name    string
			evtType string
			relType event.RelationType
			content string
		}{
			{"redaction", event.EventRedaction.Type, "", `{"redacts":"$x"}`},
			{"reaction", event.EventReaction.Type, event.RelAnnotation, `{"m.relates_to":{"rel_type":"m.annotation","event_id":"$x","key":"👍"}}`},
			{"edit", event.EventMessage.Type, event.RelReplace, `{"msgtype":"m.text","body":"* b","m.relates_to":{"rel_type":"m.replace","event_id":"$x"}}`},
			{"unstable poll response", event.EventUnstablePollResponse.Type, event.RelReference, `{"m.relates_to":{"rel_type":"m.reference","event_id":"$p"}}`},
			{"stable poll response", "m.poll.response", "", `{}`},
			{"beacon", "org.matrix.msc3489.beacon", event.RelReference, `{"m.relates_to":{"rel_type":"m.reference","event_id":"$b"}}`},
			{"verification start", event.InRoomVerificationStart.Type, event.RelReference, `{"m.relates_to":{"rel_type":"m.reference","event_id":"$v"}}`},
			{"verification key", event.InRoomVerificationKey.Type, "", `{}`},
			{"arbitrary reference child", "org.example.child", "", `{"m.relates_to":{"rel_type":"m.reference","event_id":"$p"}}`},
		}
		for _, tc := range hidden {
			if msg := s.convertEvent(&database.Event{
				ID:           id.EventID("$" + tc.name),
				RoomID:       rid,
				Sender:       "@alice:example.org",
				Type:         tc.evtType,
				RelationType: tc.relType,
				Content:      []byte(tc.content),
			}); msg != nil {
				t.Errorf("%s: expected nil, got %+v", tc.name, msg)
			}
		}
	})
}

func TestReplyAndFocusUnsupportedEvent(t *testing.T) {
	t.Parallel()
	rid := paginateRoom
	s := &Service{
		eventCache: newEventLRU(16),
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}},
		}),
	}
	s.eventCache.Put(1, &database.Event{
		RowID: 1, ID: "$poll", RoomID: rid, Sender: "@alice:example.org",
		Type: "m.poll.start", Content: []byte(`{}`),
	})
	s.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$poll_fb", RoomID: rid, Sender: "@alice:example.org",
		Type: "org.matrix.msc3381.poll.start", Content: []byte(`{"org.matrix.msc1767.text":"Vote now"}`),
	})

	replyUnsupported := s.convertEvent(&database.Event{
		RowID: 3, ID: "$re1", RoomID: rid, Sender: "@bob:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"re","m.relates_to":{"m.in_reply_to":{"event_id":"$poll"}}}`),
	})
	if replyUnsupported == nil || replyUnsupported.ReplyTo == nil {
		t.Fatalf("got %+v, want ReplyTo", replyUnsupported)
	}
	if !replyUnsupported.ReplyTo.Resolved || replyUnsupported.ReplyTo.UnsupportedType != "m.poll.start" || replyUnsupported.ReplyTo.Snippet != "" {
		t.Fatalf("ReplyTo = %+v, want resolved UnsupportedType=m.poll.start", replyUnsupported.ReplyTo)
	}

	replyFallback := s.convertEvent(&database.Event{
		RowID: 4, ID: "$re2", RoomID: rid, Sender: "@bob:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"re","m.relates_to":{"m.in_reply_to":{"event_id":"$poll_fb"}}}`),
	})
	if replyFallback == nil || replyFallback.ReplyTo == nil {
		t.Fatalf("got %+v, want ReplyTo", replyFallback)
	}
	if replyFallback.ReplyTo.UnsupportedType != "" || replyFallback.ReplyTo.Snippet != "Vote now" {
		t.Fatalf("ReplyTo = %+v, want fallback Snippet=%q", replyFallback.ReplyTo, "Vote now")
	}

	hs := &jumpDateHomeserver{
		contextEvent: map[string]any{
			"type":             "org.matrix.msc3381.poll.start",
			"event_id":         "$poll_ctx",
			"room_id":          rid,
			"sender":           "@bob:example.org",
			"origin_server_ts": time.UnixMilli(1700000000000).Add(5 * time.Second).UnixMilli(),
			"content":          map[string]any{},
		},
	}
	svc := newFocusedTestService(t, hs)
	resolved, focusErr := svc.FocusMessage(context.Background(), rid, "$poll_ctx")
	if focusErr != nil || resolved != "$poll_ctx" {
		t.Fatalf("FocusMessage = (%q, %v), want ($poll_ctx, nil)", resolved, focusErr)
	}
	svc.store.WithRLock(func(st *state.Store) {
		ft := st.FocusedTimelines[rid]
		if ft == nil {
			t.Fatal("expected FocusedTimeline to be installed")
		}
		idx := state.MessageIndexInSlice(ft.Messages, "$poll_ctx")
		if idx < 0 || ft.Messages[idx].UnsupportedType != "org.matrix.msc3381.poll.start" {
			t.Fatalf("focused messages = %+v, want $poll_ctx placeholder", ft.Messages)
		}
	})
}

func TestIngestDecryptedEventRemovesHiddenFromAllTimelines(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!dec:example.org")
	st := state.NewStore()
	s := &Service{store: st}
	placeholder := func() *state.Message {
		return &state.Message{EventID: "$resp1", RoomID: rid, Sender: "@alice:example.org", DecryptionError: "missing key"}
	}
	st.WithLock(func(store *state.Store) {
		store.Rooms[rid] = &state.Room{ID: rid, Name: "Room"}
		store.Timelines[rid] = []*state.Message{placeholder()}
		store.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{
			TargetEventID: "$resp1",
			Messages:      []*state.Message{placeholder()},
		})
		tt := store.OpenThreadLocked(rid, "$root")
		tt.Messages = []*state.Message{placeholder()}
	})

	s.ingestDecryptedEvent(rid, &database.Event{
		ID:            "$resp1",
		RoomID:        rid,
		Sender:        "@alice:example.org",
		Type:          event.EventEncrypted.Type,
		DecryptedType: event.EventUnstablePollResponse.Type,
		Decrypted:     []byte(`{"m.relates_to":{"rel_type":"m.reference","event_id":"$poll"}}`),
		Timestamp:     jsontime.UM(time.UnixMilli(1700000000000)),
	})

	st.WithRLock(func(store *state.Store) {
		if len(store.Timelines[rid]) != 0 {
			t.Fatalf("live timeline still holds hidden decrypted event: %+v", store.Timelines[rid])
		}
		if len(store.FocusedTimelines[rid].Messages) != 0 {
			t.Fatalf("focused timeline still holds hidden decrypted event: %+v", store.FocusedTimelines[rid].Messages)
		}
		if len(store.ThreadTimelines[rid].Messages) != 0 {
			t.Fatalf("thread timeline still holds hidden decrypted event: %+v", store.ThreadTimelines[rid].Messages)
		}
	})
}
