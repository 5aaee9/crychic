// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/state"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// A sync can bring a message back before its send request finishes. The message
// must then show once and as sent, now and after a restart.
func TestSendConfirmedBySyncFirst(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		withTxn  bool
		response string
	}{
		{"with transaction ID", true, `{"event_id":"$sent"}`},
		{"without transaction ID", false, `{"event_id":"$sent"}`},
		{"with transaction ID and a broken response", true, `{"event_id":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const roomID id.RoomID = "!delivered:example.org"
			var svc *Service
			svc = newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if !strings.Contains(r.URL.Path, "/send/") {
					_, _ = io.WriteString(w, "{}")
					return
				}
				synced := &database.Event{
					RoomID:    roomID,
					ID:        "$sent",
					Sender:    inviteSelf,
					Type:      event.EventMessage.Type,
					Timestamp: jsontime.UnixMilliNow(),
					Content:   jsontext.Value(`{"msgtype":"m.text","body":"hello"}`),
					Unsigned:  jsontext.Value(`{}`),
				}
				if tc.withTxn {
					synced.TransactionID = path.Base(r.URL.Path)
				}
				rowID, err := svc.client.DB.Event.Upsert(r.Context(), synced)
				if err != nil {
					t.Error(err)
				}
				rows, err := svc.client.DB.Timeline.Append(r.Context(), roomID, []database.EventRowID{rowID})
				if err != nil || len(rows) != 1 {
					t.Errorf("timeline rows = %v, err = %v", rows, err)
					return
				}
				synced.TimelineRowID = rows[0].Timeline
				svc.ingestSingleEvent(roomID, synced)
				_, _ = io.WriteString(w, tc.response)
			}))
			ctx := t.Context()
			if err := svc.client.DB.Room.CreateRow(ctx, roomID); err != nil {
				t.Fatal(err)
			}
			complete := make(chan error, 1)
			handle := svc.client.EventHandler
			svc.client.EventHandler = func(evt any) {
				handle(evt)
				if done, ok := evt.(*jsoncmd.SendComplete); ok {
					complete <- done.Error
				}
			}
			echo, err := svc.client.Send(ctx, roomID, event.EventMessage, map[string]any{"msgtype": "m.text", "body": "hello"}, true, false)
			if err != nil {
				t.Fatal(err)
			}
			svc.ingestSingleEvent(roomID, echo)
			select {
			case err := <-complete:
				if err != nil {
					t.Fatalf("send failed: %v", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no SendComplete")
			}

			check := func(when string) {
				t.Helper()
				svc.store.WithRLock(func(st *state.Store) {
					tl := st.Timelines[roomID]
					if len(tl) != 1 {
						t.Fatalf("%s: %d messages, want 1", when, len(tl))
					}
					if m := tl[0]; m.EventID != "$sent" || m.IsPending || m.SendError != "" || m.TimelineRowID == 0 {
						t.Fatalf("%s: message = %+v, want sent", when, m)
					}
				})
			}
			check("after sending")
			// Older builds stored the error of a lost response on the sent event.
			if _, err := svc.sqlDB.ExecContext(ctx, `UPDATE event SET send_error = 'timeout' WHERE event_id = '$sent'`); err != nil {
				t.Fatal(err)
			}
			svc.store.WithLock(func(st *state.Store) { st.Timelines[roomID] = nil })
			svc.loadInitialFromDB(ctx)
			svc.EnsureRoomLoaded(ctx, roomID)
			check("after restart")
		})
	}
}
