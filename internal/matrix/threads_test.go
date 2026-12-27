// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"
	"time"

	"crychic/internal/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func storeThreadEvent(t *testing.T, db *database.Database, evtID id.EventID, sender id.UserID, root id.EventID, ts int64, redacted bool) database.EventRowID {
	t.Helper()
	content, _ := json.Marshal(map[string]any{"msgtype": "m.text", "body": string(evtID)})
	evt := &database.Event{
		RoomID:    "!a:example.org",
		ID:        evtID,
		Sender:    sender,
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(ts)),
		Content:   content,
		Unsigned:  jsontext.Value("{}"),
	}
	if root != "" {
		evt.RelatesTo = root
		evt.RelationType = event.RelThread
	}
	if redacted {
		evt.RedactedBy = "$redaction"
	}
	rowID, err := db.Event.Upsert(context.Background(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestReplyTargetOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		relatesTo string
		want      id.EventID
	}{
		{"plain reply", `{"m.in_reply_to":{"event_id":"$t"}}`, "$t"},
		{"thread fallback", `{"rel_type":"m.thread","event_id":"$root","is_falling_back":true,"m.in_reply_to":{"event_id":"$t"}}`, ""},
		{"reply in thread", `{"rel_type":"m.thread","event_id":"$root","m.in_reply_to":{"event_id":"$t"}}`, "$t"},
		{"thread without reply", `{"rel_type":"m.thread","event_id":"$root"}`, ""},
	} {
		content := jsontext.Value(`{"msgtype":"m.text","body":"x","m.relates_to":` + tc.relatesTo + `}`)
		ev := &database.Event{Content: content}
		ev.RelatesTo, ev.RelationType = database.GetRelatesToFromBytes(content)
		if got := replyTargetOf(ev); got != tc.want {
			t.Errorf("%s: replyTargetOf = %q, want %q", tc.name, got, tc.want)
		}
		// Encrypted events carry m.relates_to in the clear and in the plaintext.
		enc := &database.Event{Content: jsontext.Value(`{"m.relates_to":` + tc.relatesTo + `}`), Decrypted: content}
		enc.RelatesTo, enc.RelationType = ev.RelatesTo, ev.RelationType
		if got := replyTargetOf(enc); got != tc.want {
			t.Errorf("%s (encrypted): replyTargetOf = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestLatestMainMessageRowID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	root := storeThreadEvent(t, db, "$root", "@alice:example.org", "", 1000, false)
	reply := storeThreadEvent(t, db, "$reply", "@alice:example.org", "$root", 2000, false)
	for i, rowID := range []database.EventRowID{root, reply} {
		if _, err := sqlDB.Exec(`INSERT INTO timeline (room_id, event_rowid) VALUES (?, ?)`, "!a:example.org", rowID); err != nil {
			t.Fatalf("timeline row %d: %v", i, err)
		}
	}
	got, err := latestMainMessageRowID(ctx, sqlDB, "!a:example.org", false)
	if err != nil || got != root {
		t.Fatalf("latestMainMessageRowID = %d, %v; want %d", got, err, root)
	}
	if got, err := latestMainMessageRowID(ctx, sqlDB, "!b:example.org", false); err != nil || got != 0 {
		t.Fatalf("empty room = %d, %v; want 0", got, err)
	}

	// Unsupported main-timeline events count as latest, while reference/response/reaction events do not.
	if err := db.Room.CreateRow(ctx, "!c:example.org"); err != nil {
		t.Fatal(err)
	}
	insertEvt := func(evtID id.EventID, typ string, relType event.RelationType, relTo id.EventID, ts int64) database.EventRowID {
		evt := &database.Event{
			RoomID: "!c:example.org", ID: evtID, Sender: "@alice:example.org",
			Type: typ, RelatesTo: relTo, RelationType: relType,
			Timestamp: jsontime.UM(time.UnixMilli(ts)), Content: jsontext.Value(`{}`), Unsigned: jsontext.Value(`{}`),
		}
		rid, err := db.Event.Upsert(ctx, evt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.Exec(`INSERT INTO timeline (room_id, event_rowid) VALUES (?, ?)`, "!c:example.org", rid); err != nil {
			t.Fatal(err)
		}
		return rid
	}
	poll := insertEvt("$poll", "m.poll.start", "", "", 1000)
	insertEvt("$resp", "m.poll.response", event.RelReference, "$poll", 2000)
	insertEvt("$verif", "m.key.verification.done", event.RelReference, "$poll", 3000)
	insertEvt("$react", "m.reaction", event.RelAnnotation, "$poll", 4000)
	// Responses and beacons stay hidden even without a reference relation.
	insertEvt("$resp2", "org.matrix.msc3381.poll.response", "", "", 5000)
	insertEvt("$beacon", "m.beacon", "", "", 6000)
	insertEvt("$beacon2", "org.matrix.msc3489.beacon", "", "", 7000)
	if got, err := latestMainMessageRowID(ctx, sqlDB, "!c:example.org", false); err != nil || got != poll {
		t.Fatalf("latestMainMessageRowID with unsupported+hidden = %d, %v; want %d", got, err, poll)
	}
}

func TestQueryThreadAggregates(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		self    id.UserID = "@me:example.org"
		alice   id.UserID = "@alice:example.org"
		ignored id.UserID = "@spam:example.org"
	)
	storeThreadEvent(t, db, "$root1", alice, "", 1000, false)
	storeThreadEvent(t, db, "$root2", self, "", 1100, false)
	storeThreadEvent(t, db, "$root3", alice, "", 1200, false)
	storeThreadEvent(t, db, "$a", alice, "$root1", 2000, false)
	latest1 := storeThreadEvent(t, db, "$b", alice, "$root1", 3000, false)
	storeThreadEvent(t, db, "$gone", alice, "$root1", 4000, true)
	storeThreadEvent(t, db, "$spam", ignored, "$root1", 5000, false)
	softFailed := storeThreadEvent(t, db, "$soft", alice, "$root1", 6000, false)
	if _, err := sqlDB.Exec(`UPDATE event SET unsigned = '{"io.element.synapse.soft_failed":true}' WHERE rowid = ?`, softFailed); err != nil {
		t.Fatal(err)
	}
	latest2 := storeThreadEvent(t, db, "$c", alice, "$root2", 2500, false)
	storeThreadEvent(t, db, "$d", alice, "$root3", 2600, false)
	latest3 := storeThreadEvent(t, db, "$e", self, "$root3", 2700, false)

	got, err := queryThreadAggregates(ctx, sqlDB, "!a:example.org",
		[]id.EventID{"$root1", "$root2", "$root3", "$a"}, self, []id.UserID{ignored})
	if err != nil {
		t.Fatal(err)
	}
	want := map[id.EventID]threadAggregate{
		"$root1": {count: 2, latestRowID: latest1, latestAt: time.UnixMilli(3000)},
		// The user sent the root.
		"$root2": {count: 1, participated: true, latestRowID: latest2, latestAt: time.UnixMilli(2500)},
		// The user sent a reply.
		"$root3": {count: 2, participated: true, latestRowID: latest3, latestAt: time.UnixMilli(2700)},
	}
	if len(got) != len(want) {
		t.Fatalf("aggregates = %+v, want %+v", got, want)
	}
	for root, w := range want {
		g := got[root]
		if g.count != w.count || g.participated != w.participated || g.latestRowID != w.latestRowID || !g.latestAt.Equal(w.latestAt) {
			t.Errorf("%s = %+v, want %+v", root, g, w)
		}
	}
}
