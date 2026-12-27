// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package database

import (
	"database/sql"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func insertTimelineTestEvent(t *testing.T, db *Database, roomID id.RoomID, eventID id.EventID, ts int64) EventRowID {
	t.Helper()
	rowID, err := db.Event.Upsert(t.Context(), &Event{
		RoomID:    roomID,
		ID:        eventID,
		Sender:    "@alice:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(ts)),
		Content:   jsontext.Value(`{"msgtype":"m.text","body":"hi"}`),
		Unsigned:  jsontext.Value("{}"),
	})
	if err != nil {
		t.Fatalf("upsert %s: %v", eventID, err)
	}
	return rowID
}

func TestUpgradeV45ToV46MigratesTimelineAndPrevBatch(t *testing.T) {
	raw, err := sqlite.Open("file:" + t.TempDir() + "/matrix.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := New(wrapped)
	ctx := t.Context()

	// Upgrade to v46 first, then recreate the legacy v45 timeline table and
	// reset version to 45 to exercise upgradeV46 end-to-end.
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"DROP TABLE timeline_item",
		"DROP TABLE timeline_chunk",
		`CREATE TABLE timeline (
			rowid       INTEGER PRIMARY KEY,
			room_id     TEXT    NOT NULL,
			event_rowid INTEGER NOT NULL,
			CONSTRAINT timeline_room_fkey FOREIGN KEY (room_id) REFERENCES room (room_id) ON DELETE CASCADE,
			CONSTRAINT timeline_event_fkey FOREIGN KEY (event_rowid) REFERENCES event (rowid) ON DELETE CASCADE,
			CONSTRAINT timeline_event_unique_key UNIQUE (event_rowid)
		) STRICT`,
		"UPDATE version SET version = 45, compat = 45",
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	rToken := id.RoomID("!token:example.org")
	rDone := id.RoomID("!done:example.org")
	rPruned := id.RoomID("!pruned:example.org")
	rEmpty := id.RoomID("!empty:example.org")
	type seedRoom struct {
		room   id.RoomID
		pb     string
		oldSeq int64
		newSeq int64
	}
	seeds := []seedRoom{
		{rToken, "tok_1", -15, 10},
		{rDone, PrevBatchPaginationComplete, -25, 20},
		{rPruned, PrevBatchPruned, -35, 30},
		{rEmpty, "", -45, 40},
	}
	for _, s := range seeds {
		if err := db.Room.CreateRow(ctx, s.room); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec("UPDATE room SET prev_batch = ? WHERE room_id = ?", s.pb, s.room); err != nil {
			t.Fatal(err)
		}
		r1 := insertTimelineTestEvent(t, db, s.room, id.EventID("$1_"+string(s.room)), 1000)
		r2 := insertTimelineTestEvent(t, db, s.room, id.EventID("$2_"+string(s.room)), 2000)
		if _, err := raw.Exec("INSERT INTO timeline (rowid, room_id, event_rowid) VALUES (?, ?, ?), (?, ?, ?)", s.oldSeq, s.room, r1, s.newSeq, s.room, r2); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.Upgrade(ctx); err != nil {
		t.Fatalf("upgrade v45->v46: %v", err)
	}

	var legacyExists bool
	if err := raw.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='timeline')").Scan(&legacyExists); err != nil || legacyExists {
		t.Fatalf("legacy timeline table still exists: %v, err=%v", legacyExists, err)
	}

	for _, tc := range []struct {
		room    id.RoomID
		wantGap bool
		wantPB  string
		oldSeq  int64
		newSeq  int64
	}{
		{rToken, true, "tok_1", -15, 10},
		{rDone, false, "", -25, 20},
		{rPruned, true, PrevBatchPruned, -35, 30},
		{rEmpty, true, "", -45, 40},
	} {
		head, err := db.Timeline.GetHeadChunk(ctx, tc.room)
		if err != nil || head == nil {
			t.Fatalf("%s: head = %+v, err=%v", tc.room, head, err)
		}
		if tc.wantGap {
			if head.Kind != ChunkKindGap || head.PrevBatch != tc.wantPB || !head.NextChunk.Valid {
				t.Fatalf("%s: head = %+v, want gap prev_batch=%q linked to items", tc.room, head, tc.wantPB)
			}
			items, err := db.Timeline.GetChunk(ctx, head.NextChunk.Int64)
			if err != nil || items == nil || items.Kind != ChunkKindItems || !items.PrevChunk.Valid || items.PrevChunk.Int64 != head.ID {
				t.Fatalf("%s: items chunk = %+v, err=%v", tc.room, items, err)
			}
		} else if head.Kind != ChunkKindItems || head.PrevChunk.Valid {
			t.Fatalf("%s: head = %+v, want items chunk with no leading gap", tc.room, head)
		}

		evts, err := db.Timeline.Get(ctx, tc.room, 10, TimelinePos{})
		if err != nil || len(evts) != 2 {
			t.Fatalf("%s: Get = %d events, err=%v; want 2", tc.room, len(evts), err)
		}
		if evts[0].TimelinePos.Seq != tc.newSeq || evts[1].TimelinePos.Seq != tc.oldSeq {
			t.Fatalf("%s: migrated seqs = (%d, %d), want (%d, %d)", tc.room, evts[0].TimelinePos.Seq, evts[1].TimelinePos.Seq, tc.newSeq, tc.oldSeq)
		}

		var retiredPB string
		if err := raw.QueryRow("SELECT COALESCE(prev_batch, '') FROM room WHERE room_id = ?", tc.room).Scan(&retiredPB); err != nil || retiredPB != "" {
			t.Fatalf("%s: retired prev_batch = %q, err=%v; want empty", tc.room, retiredPB, err)
		}
	}
}

func TestTimelineChunksGapStitchAndRebalance(t *testing.T) {
	_, db := openTestDB(t)
	ctx := t.Context()
	room := id.RoomID("!chunks:example.org")
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}

	rows := make([]EventRowID, 7)
	for i := 1; i <= 6; i++ {
		rows[i] = insertTimelineTestEvent(t, db, room, id.EventID(fmt.Sprintf("$%d", i)), int64(i*1000))
	}

	if err := db.Timeline.SetLeadingGap(ctx, room, "p0"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Timeline.Append(ctx, room, []EventRowID{rows[1], rows[2]}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Timeline.AppendWithGap(ctx, room, "p1", []EventRowID{rows[5], rows[6]}); err != nil {
		t.Fatal(err)
	}

	// Get from tail stops at gap p1.
	evts, err := db.Timeline.Get(ctx, room, 10, TimelinePos{})
	if err != nil {
		t.Fatal(err)
	}
	gotIDs := make([]id.EventID, len(evts))
	for i, e := range evts {
		gotIDs[i] = e.ID
	}
	if !slices.Equal(gotIDs, []id.EventID{"$6", "$5"}) {
		t.Fatalf("tail Get = %v, want [$6 $5]", gotIDs)
	}

	// Fill gap p1 with $4, $3 (newest first) and close the gap.
	gap, err := db.Timeline.GetGapBefore(ctx, room, TimelinePos{})
	if err != nil || gap == nil || gap.PrevBatch != "p1" {
		t.Fatalf("GetGapBefore = %+v, err=%v; want gap p1", gap, err)
	}
	target, rankMap, err := db.Timeline.EnsureItemsAfterGap(ctx, room, gap)
	if err != nil {
		t.Fatal(err)
	}
	if len(rankMap) != 0 {
		t.Fatalf("unexpected rebalance rankMap = %v", rankMap)
	}
	if _, err := db.Timeline.PrependToChunk(ctx, room, target, []EventRowID{rows[4], rows[3]}); err != nil {
		t.Fatal(err)
	}
	if err := db.Timeline.DeleteChunk(ctx, gap.ID); err != nil {
		t.Fatal(err)
	}

	// Now Get reads seamlessly across both stitched items chunks.
	evts, err = db.Timeline.Get(ctx, room, 10, TimelinePos{})
	if err != nil {
		t.Fatal(err)
	}
	gotIDs = make([]id.EventID, len(evts))
	for i, e := range evts {
		gotIDs[i] = e.ID
	}
	if !slices.Equal(gotIDs, []id.EventID{"$6", "$5", "$4", "$3", "$2", "$1"}) {
		t.Fatalf("stitched Get = %v, want [$6..$1]", gotIDs)
	}

	// GetAfter reads forward strictly after $1 across stitched chunks.
	afterEvts, err := db.Timeline.GetAfter(ctx, room, 10, evts[len(evts)-1].TimelinePos)
	if err != nil {
		t.Fatalf("GetAfter: %v", err)
	}
	afterIDs := make([]id.EventID, len(afterEvts))
	for i, e := range afterEvts {
		afterIDs[i] = e.ID
	}
	if !slices.Equal(afterIDs, []id.EventID{"$2", "$3", "$4", "$5", "$6"}) {
		t.Fatalf("GetAfter = %v, want [$2 $3 $4 $5 $6]", afterIDs)
	}

	// GetRange reads strictly between two positions across stitched chunks.
	rangeEvts, err := db.Timeline.GetRange(ctx, room, evts[len(evts)-1].TimelinePos, evts[0].TimelinePos, 10)
	if err != nil {
		t.Fatalf("GetRange: %v", err)
	}
	rangeIDs := make([]id.EventID, len(rangeEvts))
	for i, e := range rangeEvts {
		rangeIDs[i] = e.ID
	}
	if !slices.Equal(rangeIDs, []id.EventID{"$2", "$3", "$4", "$5"}) {
		t.Fatalf("GetRange = %v, want [$2 $3 $4 $5]", rangeIDs)
	}

	// RebalanceRoomChunks returns a valid rank remap and preserves ordering.
	beforeByID := make(map[id.EventID]TimelinePos, len(evts))
	for _, e := range evts {
		beforeByID[e.ID] = e.TimelinePos
	}
	rebalanceMap, err := db.Timeline.RebalanceRoomChunks(ctx, room)
	if err != nil {
		t.Fatalf("RebalanceRoomChunks: %v", err)
	}
	if len(rebalanceMap) == 0 {
		t.Fatal("expected non-empty rankMap from RebalanceRoomChunks")
	}
	evts, err = db.Timeline.Get(ctx, room, 10, TimelinePos{})
	if err != nil {
		t.Fatal(err)
	}
	gotIDs = make([]id.EventID, len(evts))
	for i, e := range evts {
		gotIDs[i] = e.ID
	}
	if !slices.Equal(gotIDs, []id.EventID{"$6", "$5", "$4", "$3", "$2", "$1"}) {
		t.Fatalf("post-rebalance Get = %v, want [$6..$1]", gotIDs)
	}
	for _, e := range evts {
		wantPos := RemapTimelinePos(beforeByID[e.ID], rebalanceMap)
		if e.TimelinePos != wantPos {
			t.Fatalf("event %s post-rebalance pos = %+v, want remapped %+v", e.ID, e.TimelinePos, wantPos)
		}
	}
}

func TestTimelineQueryPlansUseIndexesWithoutTempSort(t *testing.T) {
	raw, db := openTestDB(t)
	ctx := t.Context()
	room := id.RoomID("!plan:example.org")
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	r1 := insertTimelineTestEvent(t, db, room, "$1", 1000)
	if _, err := db.Timeline.Append(ctx, room, []EventRowID{r1}); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name  string
		query string
		args  []any
	}{
		{"tail", getTimelineTailQuery, []any{room, 50}},
		{"tail_after_gap", getTimelineTailAfterGapQuery, []any{room, int64(-1), 50}},
		{"before", getTimelineBeforeQuery, []any{room, int64(0), int64(10), 50}},
		{"before_after_gap", getTimelineBeforeAfterGapQuery, []any{room, int64(-1), int64(0), int64(10), 50}},
		{"from", getTimelineFromQuery, []any{room, int64(0), int64(1), 50}},
		{"from_before_gap", getTimelineFromBeforeGapQuery, []any{room, int64(0), int64(10), int64(1), 50}},
		{"after", getTimelineAfterQuery, []any{room, int64(0), int64(1), 50}},
		{"after_before_gap", getTimelineAfterBeforeGapQuery, []any{room, int64(0), int64(10), int64(1), 50}},
		{"range", getTimelineRangeQuery, []any{room, int64(-1), int64(1), int64(1), int64(10), 50}},
		{"latest_before", getLatestTimelineEventIDBeforeQuery, []any{room, int64(10)}},
		{"earliest_event", getEarliestTimelineEventIDQuery, []any{room}},
		{"latest_non_echo", `SELECT e.event_id, e.timestamp, c.sort_rank, ti.seq
			FROM timeline_chunk c
			CROSS JOIN timeline_item ti ON ti.chunk_id = c.id
			JOIN event e ON e.rowid = ti.event_rowid
			WHERE c.room_id = ? AND c.kind = 0 AND e.event_id NOT LIKE '~%'
			ORDER BY c.sort_rank DESC, ti.seq DESC LIMIT 1`, []any{room}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, err := raw.QueryContext(ctx, "EXPLAIN QUERY PLAN "+tc.query, tc.args...)
			if err != nil {
				t.Fatalf("explain failed: %v", err)
			}
			defer func() { _ = rows.Close() }()
			var details []string
			for rows.Next() {
				var id, parent, notUsed int
				var detail string
				if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
					t.Fatal(err)
				}
				details = append(details, detail)
			}
			plan := strings.Join(details, "\n")
			if strings.Contains(strings.ToUpper(plan), "TEMP B-TREE FOR ORDER BY") {
				t.Fatalf("query uses temp B-tree sort:\n%s", plan)
			}
			if !strings.Contains(plan, "timeline_chunk_room_kind_rank_idx") && !strings.Contains(plan, "timeline_chunk_room_rank_idx") {
				t.Fatalf("query did not use a timeline_chunk rank index:\n%s", plan)
			}
			if !strings.Contains(plan, "SEARCH ti USING INDEX sqlite_autoindex_timeline_item_1") {
				t.Fatalf("query did not drive timeline_item by chunk_id PK index:\n%s", plan)
			}
		})
	}

	var _ *sql.DB = raw
}
