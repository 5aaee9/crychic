// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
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

	if err := svc.SendText(t.Context(), roomID, mxrich.MarkdownDraft("first"), Relation{}, false, nil); err != nil {
		t.Fatal(err)
	}
	wait(started, "send request")
	if err := svc.SendText(t.Context(), roomID, mxrich.MarkdownDraft("queued"), Relation{}, false, nil); err != nil {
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

func TestUnsentMessagesRecoveredOnRoomLoad(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!recover:example.org"
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/send/") {
			_, _ = io.WriteString(w, `{"event_id":"$resent1"}`)
			return
		}
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := t.Context()
	if err := svc.client.DB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	synced := &database.Event{
		RoomID:    roomID,
		ID:        "$synced1",
		Sender:    inviteSelf,
		Type:      event.EventMessage.Type,
		Timestamp: jsontime.UM(now.Add(-2 * time.Minute)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"already synced"}`),
		Unsigned:  jsontext.Value(`{}`),
	}
	rowID, err := svc.client.DB.Event.Insert(ctx, synced)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.client.DB.Timeline.Append(ctx, roomID, []database.EventRowID{rowID}); err != nil {
		t.Fatal(err)
	}
	failed := &database.Event{
		RoomID:        roomID,
		ID:            "~txn-failed",
		Sender:        inviteSelf,
		Type:          event.EventMessage.Type,
		Timestamp:     jsontime.UM(now.Add(-time.Minute)),
		Content:       jsontext.Value(`{"msgtype":"m.text","body":"failed earlier"}`),
		Unsigned:      jsontext.Value(`{}`),
		TransactionID: "txn-failed",
		SendError:     "network down",
	}
	if _, err := svc.client.DB.Event.Insert(ctx, failed); err != nil {
		t.Fatal(err)
	}
	interrupted := &database.Event{
		RoomID:        roomID,
		ID:            "~txn-interrupted",
		Sender:        inviteSelf,
		Type:          event.EventMessage.Type,
		Timestamp:     jsontime.UM(now),
		Content:       jsontext.Value(`{"msgtype":"m.text","body":"interrupted mid-send"}`),
		Unsigned:      jsontext.Value(`{}`),
		TransactionID: "txn-interrupted",
		SendError:     "not sent",
	}
	if _, err := svc.client.DB.Event.Insert(ctx, interrupted); err != nil {
		t.Fatal(err)
	}

	complete := make(chan struct{}, 2)
	handle := svc.client.EventHandler
	svc.client.EventHandler = func(evt any) {
		handle(evt)
		if _, ok := evt.(*jsoncmd.SendComplete); ok {
			complete <- struct{}{}
		}
	}

	// Simulate startup DB load + opening the room.
	svc.loadInitialFromDB(ctx)
	svc.EnsureRoomLoaded(ctx, roomID)

	byBody := func() map[string]state.Message {
		out := make(map[string]state.Message)
		svc.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Timelines[roomID] {
				out[m.Body] = *m
			}
		})
		return out
	}

	msgs := byBody()
	if len(msgs) != 3 {
		t.Fatalf("loaded %d messages, want 3: %+v", len(msgs), msgs)
	}
	if m := msgs["failed earlier"]; !m.IsPending || m.SendError != "network down" || !m.TimelinePos.IsZero() {
		t.Fatalf("failed echo = %+v, want pending with SendError='network down' and zero TimelinePos", m)
	}
	if m := msgs["interrupted mid-send"]; !m.IsPending || m.SendError != hicli.SendErrorInterrupted || !m.TimelinePos.IsZero() {
		t.Fatalf("interrupted echo = %+v, want pending with SendError=%q and zero TimelinePos", m, hicli.SendErrorInterrupted)
	}

	// Resending the interrupted message succeeds and promotes it to the server event ID.
	if err := svc.ResendMessage(ctx, roomID, "txn-interrupted"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-complete:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for resend SendComplete")
	}
	if m := byBody()["interrupted mid-send"]; m.IsPending || m.SendError != "" || m.EventID != "$resent1" {
		t.Fatalf("resent message = %+v, want delivered $resent1", m)
	}

	// Canceling the failed message removes it from both the timeline and DB.
	if err := svc.CancelSending(ctx, "txn-failed"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-complete:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancel SendComplete")
	}
	if _, ok := byBody()["failed earlier"]; ok {
		t.Fatal("canceled failed message still in timeline")
	}
	if unsent, err := svc.client.DB.Event.GetUnsentByRoom(ctx, roomID); err != nil || len(unsent) != 0 {
		t.Fatalf("remaining unsent = %d, err = %v", len(unsent), err)
	}
}

// An unsent message older than the loaded history must not become the earliest
// message: the chat list loads another page only once that one changes.
func TestOldUnsentMessageWaitsForItsHistory(t *testing.T) {
	t.Parallel()
	const roomID id.RoomID = "!oldunsent:example.org"
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := t.Context()
	if err := svc.client.DB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Add(-5 * time.Hour).Truncate(time.Millisecond)
	insert := func(ev *database.Event) database.EventRowID {
		t.Helper()
		ev.RoomID, ev.Sender, ev.Type = roomID, inviteSelf, event.EventMessage.Type
		ev.Content, ev.Unsigned = jsontext.Value(`{"msgtype":"m.text","body":"hi"}`), jsontext.Value(`{}`)
		rowID, err := svc.client.DB.Event.Insert(ctx, ev)
		if err != nil {
			t.Fatal(err)
		}
		return rowID
	}
	rows := make([]database.EventRowID, 200)
	for i := range rows {
		rows[i] = insert(&database.Event{
			ID:        id.EventID(fmt.Sprintf("$e%03d", i)),
			Timestamp: jsontime.UM(start.Add(time.Duration(i) * time.Minute)),
		})
	}
	if _, err := svc.client.DB.Timeline.Append(ctx, roomID, rows); err != nil {
		t.Fatal(err)
	}
	insert(&database.Event{
		ID:            "~txn-old",
		TransactionID: "txn-old",
		SendError:     "network down",
		Timestamp:     jsontime.UM(start.Add(100*time.Minute + 30*time.Second)),
	})

	check := func(first id.EventID, unsentAt int) {
		t.Helper()
		svc.store.WithRLock(func(st *state.Store) {
			tl := st.Timelines[roomID]
			if len(tl) == 0 || tl[0].EventID != first {
				t.Fatalf("earliest message of %d is not %s", len(tl), first)
			}
			if got := state.MessageIndexInSlice(tl, "~txn-old"); got != unsentAt {
				t.Fatalf("unsent message at %d, want %d", got, unsentAt)
			}
		})
	}
	svc.EnsureRoomLoaded(ctx, roomID)
	check("$e150", -1)
	for _, want := range []struct {
		first    id.EventID
		unsentAt int
	}{{"$e110", -1}, {"$e070", 31}, {"$e030", 71}} {
		if err := svc.PaginateOlder(ctx, roomID); err != nil {
			t.Fatal(err)
		}
		check(want.first, want.unsentAt)
	}
}
