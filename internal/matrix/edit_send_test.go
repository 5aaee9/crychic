// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func TestEditMessageWaitsForServer(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!edit:example.org"
	for _, tt := range []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{name: "accepted", status: http.StatusOK, body: `{"event_id":"$edit"}`},
		{name: "rejected", status: http.StatusForbidden, body: `{"errcode":"M_FORBIDDEN","error":"not allowed"}`, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			t.Cleanup(func() {
				select {
				case <-release:
				default:
					close(release)
				}
			})
			svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if !strings.Contains(r.URL.Path, "/send/") {
					_, _ = io.WriteString(w, "{}")
					return
				}
				select {
				case started <- struct{}{}:
				default:
				}
				<-release
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			if err := svc.client.DB.Room.CreateRow(context.Background(), roomID); err != nil {
				t.Fatal(err)
			}
			svc.store.WithLock(func(st *state.Store) {
				st.Account.UserID = inviteSelf
				st.Rooms[roomID] = &state.Room{ID: roomID}
				st.UpsertMessageLocked(roomID, &state.Message{
					EventID:    "$orig",
					RoomID:     roomID,
					Sender:     inviteSelf,
					SenderName: "Me",
					Body:       "Original",
					Timestamp:  time.Now(),
				})
			})

			errCh := make(chan error, 1)
			go func() {
				errCh <- svc.EditMessage(context.Background(), roomID, "$orig", mxrich.MarkdownDraft("Edited"), false, nil)
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("no edit request")
			}
			assertMessage := func(wantBody string, wantEdited bool) {
				t.Helper()
				svc.store.WithRLock(func(st *state.Store) {
					msgs := st.Timelines[roomID]
					if len(msgs) != 1 || msgs[0].Body != wantBody || msgs[0].IsEdited != wantEdited {
						t.Fatalf("timeline = %+v, want body %q edited=%v", msgs, wantBody, wantEdited)
					}
				})
			}
			assertMessage("Original", false)

			close(release)
			var err error
			select {
			case err = <-errCh:
			case <-time.After(3 * time.Second):
				t.Fatal("edit did not finish")
			}
			if tt.wantErr {
				if err == nil {
					t.Fatal("rejected edit returned nil")
				}
				assertMessage("Original", false)
			} else {
				if err != nil {
					t.Fatalf("accepted edit: %v", err)
				}
				assertMessage("Edited", true)
			}
		})
	}
}
