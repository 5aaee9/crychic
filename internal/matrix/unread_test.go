// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"maps"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestQueryUnreadByThread(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room = id.RoomID("!a:example.org")
		self = id.UserID("@me:example.org")
	)
	add := func(evtID id.EventID, root id.EventID, ut database.UnreadType) {
		t.Helper()
		sender := id.UserID("@alice:example.org")
		if ut == database.UnreadTypeNone {
			sender = self
		}
		evt := &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: "m.room.message",
			Timestamp: jsontime.UM(time.Now()), Content: jsontext.Value(`{"msgtype":"m.text","body":"x"}`),
			Unsigned: jsontext.Value("{}"), UnreadType: ut,
		}
		if root != "" {
			evt.RelatesTo, evt.RelationType = root, event.RelThread
		}
		rowID, err := db.Event.Upsert(ctx, evt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Timeline.Append(ctx, room, []database.EventRowID{rowID}); err != nil {
			t.Fatal(err)
		}
	}
	receipt := func(evtID id.EventID, thread string) {
		t.Helper()
		if _, err := sqlDB.Exec(`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp) VALUES (?, ?, 'm.read', ?, ?, 0)
			ON CONFLICT (room_id, user_id, receipt_type, thread_id) DO UPDATE SET event_id = excluded.event_id`, room, self, thread, evtID); err != nil {
			t.Fatal(err)
		}
	}
	count := func() map[string]state.UnreadCounts {
		t.Helper()
		got, err := queryUnreadByThread(ctx, sqlDB, room, self)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	add("$m1", "", database.UnreadTypeNormal)
	add("$root", "", database.UnreadTypeNormal)
	add("$t1", "$root", database.UnreadTypeNormal)
	add("$m2", "", database.UnreadTypeNormal|database.UnreadTypeNotify)
	add("$t2", "$root", database.UnreadTypeNormal|database.UnreadTypeHighlight|database.UnreadTypeMention)
	add("$m3", "", database.UnreadTypeNormal)

	if got := count(); len(got) != 0 {
		t.Fatalf("without receipts = %v, want nothing unread", got)
	}

	// The user's own message in the thread reads only the thread.
	receipt("$m1", "main")
	receipt("$t1", "")
	got := count()
	if want := (state.UnreadCounts{Messages: 3, Notifications: 1}); got["main"] != want {
		t.Errorf("main = %+v, want %+v", got["main"], want)
	}
	if want := (state.UnreadCounts{Messages: 1, Highlights: 1, Mentions: 1}); got["$root"] != want {
		t.Errorf("thread = %+v, want %+v", got["$root"], want)
	}

	// Reading the thread leaves the main timeline unread.
	receipt("$t2", "$root")
	if got := count(); got["$root"] != (state.UnreadCounts{}) || got["main"].Messages != 3 {
		t.Errorf("after reading the thread = %+v", got)
	}

	// An unthreaded receipt on a main event reads everything before it.
	receipt("$m3", "")
	if got := count(); len(got) != 0 {
		t.Errorf("after an unthreaded receipt = %+v, want nothing unread", got)
	}

	// The user's own message reads the main timeline even after hicli
	// overwrites its unthreaded receipt with a later own thread reply.
	add("$m4", "", database.UnreadTypeNormal)
	add("$mine", "", database.UnreadTypeNone)
	add("$t3", "$root", database.UnreadTypeNormal)
	add("$mine2", "$root", database.UnreadTypeNone)
	receipt("$mine2", "")
	if got := count(); len(got) != 0 {
		t.Errorf("after own messages = %+v, want nothing unread", got)
	}

	// A thread the user never touched counts from the main read position.
	add("$root2", "", database.UnreadTypeNormal)
	add("$u1", "$root2", database.UnreadTypeNormal)
	receipt("$root2", "main")
	if got := count(); got["main"] != (state.UnreadCounts{}) || got["$root2"].Messages != 1 {
		t.Errorf("new thread = %+v, want only its reply unread", got)
	}
}

func TestQueryUnreadGap(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room = id.RoomID("!gap:example.org")
		self = id.UserID("@me:example.org")
	)
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	if err := db.Timeline.SetLeadingGap(ctx, room, "older"); err != nil {
		t.Fatal(err)
	}
	for i, ut := range []database.UnreadType{database.UnreadTypeNormal, database.UnreadTypeNormal | database.UnreadTypeHighlight | database.UnreadTypeMention} {
		rowID, err := db.Event.Upsert(ctx, &database.Event{
			RoomID: room, ID: id.EventID(fmt.Sprintf("$e%d", i)), Sender: "@alice:example.org", Type: "m.room.message",
			Timestamp: jsontime.UM(time.Now()), Content: jsontext.Value(`{"msgtype":"m.text","body":"x"}`),
			Unsigned: jsontext.Value("{}"), UnreadType: ut,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Timeline.Append(ctx, room, []database.EventRowID{rowID}); err != nil {
			t.Fatal(err)
		}
	}
	// The receipt points at an event older than the stored timeline.
	if _, err := sqlDB.Exec(`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp) VALUES (?, ?, 'm.read', '', '$old', 0)`, room, self); err != nil {
		t.Fatal(err)
	}
	gap, err := queryUnreadGap(ctx, sqlDB, room, self)
	if err != nil {
		t.Fatal(err)
	}
	want := unreadGap{hasReceipt: true, moreBefore: true, stored: state.UnreadCounts{Messages: 2, Highlights: 1, Mentions: 1}}
	if gap != want {
		t.Errorf("gap = %+v, want %+v", gap, want)
	}
	if byThread, _ := queryUnreadByThread(ctx, sqlDB, room, self); len(byThread) != 0 {
		t.Errorf("thread counts without a stored read position = %v", byThread)
	}
}

func TestFollowedThreads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room = id.RoomID("!f:example.org")
		self = id.UserID("@me:example.org")
	)
	add := func(evtID, root id.EventID, sender id.UserID) {
		t.Helper()
		evt := &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: "m.room.message",
			Timestamp: jsontime.UM(time.Now()), Content: jsontext.Value(`{"msgtype":"m.text","body":"x"}`),
			Unsigned: jsontext.Value("{}"),
		}
		if root != "" {
			evt.RelatesTo, evt.RelationType = root, event.RelThread
		}
		if _, err := db.Event.Upsert(ctx, evt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, room); err != nil {
		t.Fatal(err)
	}
	const alice = id.UserID("@alice:example.org")
	add("$mine", "", alice)
	add("$mine.r", "$mine", self)
	add("$other", "", alice)
	add("$other.r", "$other", alice)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = self
		s.Threads[room] = map[id.EventID]state.ThreadSummary{"$srv": {Count: 9, Participated: true}}
	})
	svc := &Service{store: st, sqlDB: sqlDB}
	got := svc.followedThreads(ctx, room, map[id.EventID]state.UnreadCounts{
		"$mine":  {Messages: 1},
		"$other": {Messages: 1},
		"$srv":   {Messages: 1},
		"$hl":    {Messages: 1, Notifications: 1, Highlights: 1},
	})
	want := map[id.EventID]bool{"$mine": true, "$srv": true, "$hl": true}
	if !maps.Equal(got, want) {
		t.Fatalf("followed = %v, want %v", got, want)
	}
}

func TestQueryUnreadMentions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room  = id.RoomID("!mentions:example.org")
		self  = id.UserID("@me:example.org")
		alice = id.UserID("@alice:example.org")
		bob   = id.UserID("@bob:example.org")
	)
	if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, room); err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	seq := 0
	add := func(evtID, root id.EventID, sender id.UserID, ut database.UnreadType) {
		t.Helper()
		seq++
		evt := &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: "m.room.message",
			Timestamp: jsontime.UM(t0.Add(time.Duration(seq) * time.Minute)),
			Content:   jsontext.Value(`{"msgtype":"m.text","body":"x"}`),
			Unsigned:  jsontext.Value("{}"), UnreadType: ut,
		}
		if root != "" {
			evt.RelatesTo, evt.RelationType = root, event.RelThread
		}
		rowID, err := db.Event.Upsert(ctx, evt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Timeline.Append(ctx, room, []database.EventRowID{rowID}); err != nil {
			t.Fatal(err)
		}
	}
	add("$read_mention", "", alice, database.UnreadTypeNormal|database.UnreadTypeHighlight|database.UnreadTypeMention)
	add("$m_plain", "", alice, database.UnreadTypeNormal)
	add("$m_hl", "", alice, database.UnreadTypeNormal|database.UnreadTypeHighlight)
	add("$root", "", bob, database.UnreadTypeNormal)
	add("$t_mention", "$root", bob, database.UnreadTypeNormal|database.UnreadTypeMention)
	add("$m_both", "", bob, database.UnreadTypeNormal|database.UnreadTypeHighlight|database.UnreadTypeMention)

	if _, err := sqlDB.Exec(`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp) VALUES (?, ?, 'm.read', 'main', '$read_mention', 0)`, room, self); err != nil {
		t.Fatal(err)
	}

	got, err := queryUnreadMentions(ctx, sqlDB, room, self, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("len(got) = %d (%+v), want 3", len(got), got)
	}
	wantIDs := []id.EventID{"$m_hl", "$t_mention", "$m_both"}
	wantRoots := []id.EventID{"", "$root", ""}
	for i := range wantIDs {
		if got[i].EventID != wantIDs[i] || got[i].ThreadRoot != wantRoots[i] {
			t.Fatalf("got[%d] = (%q, root=%q), want (%q, root=%q)", i, got[i].EventID, got[i].ThreadRoot, wantIDs[i], wantRoots[i])
		}
	}

	// Gap fallback returns all stored mentions from others in chronological order.
	gapGot, err := queryUnreadMentions(ctx, sqlDB, room, self, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(gapGot) != 4 || gapGot[0].EventID != "$read_mention" || gapGot[3].EventID != "$m_both" {
		t.Fatalf("gapFallback got = %+v, want 4 mentions starting with $read_mention", gapGot)
	}
}

func TestQueryUnreadGapAfterOwnReadPosition(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room = id.RoomID("!midgap:example.org")
		self = id.UserID("@me:example.org")
	)
	if err := db.Room.CreateRow(ctx, room); err != nil {
		t.Fatal(err)
	}
	upsert := func(evtID id.EventID, sender id.UserID, ut database.UnreadType) database.EventRowID {
		t.Helper()
		rowID, err := db.Event.Upsert(ctx, &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: "m.room.message",
			Timestamp: jsontime.UM(time.Now()), Content: jsontext.Value(`{"msgtype":"m.text","body":"x"}`),
			Unsigned: jsontext.Value("{}"), UnreadType: ut,
		})
		if err != nil {
			t.Fatal(err)
		}
		return rowID
	}

	rOldOwn := upsert("$old_own", self, database.UnreadTypeNone)
	if _, err := db.Timeline.Append(ctx, room, []database.EventRowID{rOldOwn}); err != nil {
		t.Fatal(err)
	}
	rNewOther := upsert("$new_other", "@alice:example.org", database.UnreadTypeNormal)
	if _, err := db.Timeline.AppendWithGap(ctx, room, "p_mid", []database.EventRowID{rNewOther}); err != nil {
		t.Fatal(err)
	}

	gap, err := queryUnreadGap(ctx, sqlDB, room, self)
	if err != nil {
		t.Fatal(err)
	}
	if !gap.ownLocal || !gap.moreBefore || !gap.gapAfterOwn {
		t.Fatalf("gap before catching up = %+v, want ownLocal=true moreBefore=true gapAfterOwn=true", gap)
	}

	// Reading the newer chunk with an unthreaded receipt clears gapAfterOwn
	// even though $old_own remains in the chunk before the gap.
	if _, err := sqlDB.Exec(`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp) VALUES (?, ?, 'm.read', '', '$new_other', 0)`, room, self); err != nil {
		t.Fatal(err)
	}
	gap, err = queryUnreadGap(ctx, sqlDB, room, self)
	if err != nil {
		t.Fatal(err)
	}
	if gap.gapAfterOwn {
		t.Fatalf("gap after reading newest chunk = %+v, want gapAfterOwn=false", gap)
	}
}
