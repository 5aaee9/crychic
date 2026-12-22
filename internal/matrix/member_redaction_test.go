// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
)

func TestSyncMarksMessagesRedactedByBan(t *testing.T) {
	t.Parallel()
	const rid id.RoomID = "!ban:example.org"
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$spam", RoomID: rid, Sender: "@bob:example.org", Body: "spam"})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$old", RoomID: rid, Sender: "@bob:example.org", Body: "hello"})
	})
	svc := &Service{store: st, roomState: testRoomState(nil)}
	bob := "@bob:example.org"
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{rid: {Events: []*database.Event{
		{RowID: 1, ID: "$spam", RoomID: rid, Sender: "@bob:example.org", Type: event.EventMessage.Type, Content: []byte(`{"msgtype":"m.text","body":"spam"}`), RedactedBy: "$ban"},
		{RowID: 2, ID: "$ban", RoomID: rid, Sender: "@mod:example.org", Type: event.StateMember.Type, StateKey: &bob, Content: []byte(`{"membership":"ban","reason":"flooding"}`)},
	}}}})
	st.WithRLock(func(s *state.Store) {
		for _, msg := range s.Timelines[rid] {
			switch msg.EventID {
			case "$spam":
				if !msg.IsRedacted || msg.Body != "" || msg.RedactedBySender != "@mod:example.org" || msg.RedactedReason != "flooding" {
					t.Errorf("banned user's message = %+v, want redacted by the moderator", msg)
				}
			case "$old":
				if msg.IsRedacted {
					t.Error("message the ban did not redact was marked redacted")
				}
			}
		}
	})
}
