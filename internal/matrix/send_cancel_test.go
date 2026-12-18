// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestCancelSending(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!r:example.org"
	started := make(chan struct{}, 2)
	var sends atomic.Int32
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			sends.Add(1)
			// The server notices a closed connection only after the body is read.
			_, _ = io.Copy(io.Discard, r.Body)
			started <- struct{}{}
			<-r.Context().Done()
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	if err := svc.client.DB.Room.CreateRow(t.Context(), roomID); err != nil {
		t.Fatal(err)
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf; st.Rooms[roomID] = &state.Room{ID: roomID} })
	complete := make(chan struct{}, 2)
	handle := svc.client.EventHandler
	svc.client.EventHandler = func(evt any) {
		handle(evt)
		if _, ok := evt.(*jsoncmd.SendComplete); ok {
			complete <- struct{}{}
		}
	}
	wait := func(ch chan struct{}, what string) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatalf("no %s", what)
		}
	}
	echoes := func() map[string]state.Message {
		t.Helper()
		out := make(map[string]state.Message)
		svc.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Timelines[roomID] {
				out[m.Body] = *m
			}
		})
		return out
	}
	cancel := func(txnID string) {
		t.Helper()
		if err := svc.CancelSending(t.Context(), txnID); err != nil {
			t.Fatal(err)
		}
		wait(complete, "send result")
	}

	if err := svc.SendText(t.Context(), roomID, "first", Relation{}, false, nil); err != nil {
		t.Fatal(err)
	}
	wait(started, "send request")
	if err := svc.SendText(t.Context(), roomID, "queued", Relation{}, false, nil); err != nil {
		t.Fatal(err)
	}
	cancel(echoes()["queued"].TransactionID)
	if _, ok := echoes()["queued"]; ok {
		t.Fatal("canceled queued message is still shown")
	}

	first := echoes()["first"]
	cancel(first.TransactionID)
	if aborted := echoes()["first"]; !aborted.IsPending || !aborted.SendAborted || aborted.SendError == "" {
		t.Fatalf("aborted message = %+v, want a failed aborted echo", aborted)
	}
	cancel(first.TransactionID)
	if len(echoes()) != 0 {
		t.Fatal("canceled aborted message is still shown")
	}
	if n := sends.Load(); n != 1 {
		t.Fatalf("send requests = %d, want 1", n)
	}
}
