// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/delayed"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestLeaveCancelsScheduled(t *testing.T) {
	t.Parallel()
	cancelled := make(chan struct{}, 1)
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/delayed_events/syd_a/cancel") {
			cancelled <- struct{}{}
		}
		_, _ = w.Write([]byte("{}"))
	}))
	const rid = id.RoomID("!r:x")
	svc.caps.value.DelayedEvents.API = delayed.Stable
	if err := svc.client.DB.Room.CreateRow(t.Context(), rid); err != nil {
		t.Fatal(err)
	}
	seedScheduled(t, svc, state.ScheduledMessage{DelayID: "syd_a", RoomID: rid, SendAt: time.Now().Add(time.Hour)})
	if err := svc.LeaveRoom(t.Context(), rid); err != nil {
		t.Fatal(err)
	}
	if scheduledLeft(t, svc) != 0 {
		t.Fatal("scheduled message retained")
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("delayed event not cancelled")
	}
}

func TestLeaveAndForgetRoomFailureKeepsHistory(t *testing.T) {
	t.Parallel()
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/forget") {
			writeMatrixError(w, http.StatusForbidden, "M_FORBIDDEN", "denied")
			return
		}
		_, _ = w.Write([]byte("{}"))
	}))
	const rid = id.RoomID("!archive:x")
	ctx := t.Context()
	if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
		t.Fatal(err)
	}
	row := storeMessage(t, svc.client.DB, rid, 1, "searchable")
	if _, err := svc.client.DB.Timeline.Append(ctx, rid, []database.EventRowID{row}); err != nil {
		t.Fatal(err)
	}
	if err := svc.LeaveAndForgetRoom(ctx, rid); err == nil {
		t.Fatal("missing /forget error")
	}
	if rooms := svc.store.LeftRoomList(); len(rooms) != 1 || rooms[0].ID != rid {
		t.Fatalf("archive: %+v", rooms)
	}
	svc.EnsureRoomLoaded(ctx, rid)
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[rid]) != 1 || st.Rooms[rid] != nil {
			t.Errorf("history not isolated: timeline=%d joined=%v", len(st.Timelines[rid]), st.Rooms[rid] != nil)
		}
	})
	if rows, err := searchEventRowIDs(ctx, svc.sqlDB, "searchable", nil, "", SearchNewest, 10, 0); err != nil || len(rows) != 0 {
		t.Fatalf("global search included left room: %v %v", rows, err)
	}
	if rows, err := searchEventRowIDs(ctx, svc.sqlDB, "searchable", []id.RoomID{rid}, "", SearchNewest, 10, 0); err != nil || len(rows) != 1 || rows[0] != row {
		t.Fatalf("room history missing: %v %v", rows, err)
	}
}

func TestLeaveAndForget(t *testing.T) {
	t.Parallel()
	for _, forced := range []bool{false, true} {
		var forget atomic.Int32
		svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/forget") {
				forget.Add(1)
			}
			_, _ = w.Write([]byte("{}"))
		}))
		ctx := t.Context()
		const rid = id.RoomID("!room:x")
		svc.caps.value.ForgetForcedUponLeave = forced
		svc.QueueReadPosition(rid, state.ReadPosition{EventID: "$queued"}, false)
		if err := svc.client.DB.Room.CreateRow(ctx, rid); err != nil {
			t.Fatal(err)
		}
		if err := svc.SaveReadPosition(ctx, rid, state.ReadPosition{EventID: "$a"}); err != nil {
			t.Fatal(err)
		}
		if err := saveRevealedMediaDB(ctx, svc.sqlDB, rid, "$a"); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		svc.cache.PutTranslation("k", string(rid), "$a", []byte("test"), now.Add(time.Hour), now)
		if err := svc.LeaveRoom(ctx, rid); err != nil {
			t.Fatal(err)
		}
		if svc.store.IsLeftRoom(rid) == forced || forget.Load() != 0 {
			t.Fatal("wrong leave behavior")
		}
		if !forced {
			result, err := svc.ExecuteSlashCommand(ctx, "!other:x", "/forget !room:x", Relation{})
			if err != nil || result.FeedbackKind != CmdFeedbackForgotten || result.LeftRoom || forget.Load() != 1 {
				t.Fatalf("forget: %+v %v (%d calls)", result, err, forget.Load())
			}
		}
		svc.FlushReadPositions()
		if svc.store.IsLeftRoom(rid) {
			t.Fatal("forgotten room still visible")
		}
		if positions, err := loadReadPositionsDB(ctx, svc.sqlDB); err != nil || len(positions) != 0 {
			t.Fatalf("positions %v %v", positions, err)
		}
		if revealed, err := loadRevealedMediaDB(ctx, svc.sqlDB); err != nil || len(revealed) != 0 {
			t.Fatalf("media %v %v", revealed, err)
		}
		if _, _, ok := svc.cache.GetTranslation("k", now); ok {
			t.Fatal("translation retained")
		}
	}
}
