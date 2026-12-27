// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestSyncReceiptResolutionForHiddenAndThreadEvents(t *testing.T) {
	h, ctx, sc := leftClient(t)

	// Sync 1: Alice sends $m1, Bob sends $m2, Bob sends a thread reply $t1 under $m1.
	syncJoined(t, h, ctx, `{
		"timeline": {"events": [
			{"type":"m.room.message","event_id":"$m1","origin_server_ts":1000,"sender":"@alice:example.org","content":{"msgtype":"m.text","body":"root"}},
			{"type":"m.room.message","event_id":"$m2","origin_server_ts":2000,"sender":"@bob:example.org","content":{"msgtype":"m.text","body":"hi"}},
			{"type":"m.room.message","event_id":"$t1","origin_server_ts":3000,"sender":"@bob:example.org","content":{"msgtype":"m.text","body":"in thread","m.relates_to":{"rel_type":"m.thread","event_id":"$m1"}}}
		]}
	}`)

	sr := sc.Rooms[sendTestRoom]
	if sr == nil {
		t.Fatal("missing sync room payload")
	}

	// Bob's injected main receipt on $m2 must exist with non-zero TimelinePos,
	// and Bob's thread reply $t1 must be tagged with ThreadID=$m1 instead of "".
	var sawBobMain, sawBobThread bool
	for evtID, list := range sr.Receipts {
		for _, rc := range list {
			if rc.UserID != "@bob:example.org" {
				continue
			}
			if evtID == "$m2" && rc.ThreadID == "" && !rc.TimelinePos.IsZero() {
				sawBobMain = true
			}
			if evtID == "$t1" && rc.ThreadID == "$m1" && !rc.TimelinePos.IsZero() {
				sawBobThread = true
			}
		}
	}
	if !sawBobMain || !sawBobThread {
		t.Fatalf("receipts = %+v, want sawBobMain=%v sawBobThread=%v", sr.Receipts, sawBobMain, sawBobThread)
	}

	// Sync 2: Carol sends an ephemeral unthreaded m.read on $t1 (thread reply) and
	// Dave sends an ephemeral m.read on a new hidden reaction $react.
	delete(sc.Rooms, sendTestRoom)
	syncJoined(t, h, ctx, `{
		"timeline": {"events": [
			{"type":"m.reaction","event_id":"$react","origin_server_ts":4000,"sender":"@alice:example.org","content":{"m.relates_to":{"rel_type":"m.annotation","event_id":"$m1","key":"👍"}}}
		]},
		"ephemeral": {"events": [
			{"type":"m.receipt","content":{
				"$t1": {"m.read": {"@carol:example.org": {"ts": 4100}}},
				"$react": {"m.read": {"@dave:example.org": {"ts": 4200}}}
			}}
		]}
	}`)

	sr = sc.Rooms[sendTestRoom]
	if sr == nil {
		t.Fatal("missing sync 2 room payload")
	}
	var carolThread event.ThreadID
	var davePos database.TimelinePos
	for _, rc := range sr.Receipts["$t1"] {
		if rc.UserID == "@carol:example.org" {
			carolThread = rc.ThreadID
		}
	}
	for _, rc := range sr.Receipts["$react"] {
		if rc.UserID == "@dave:example.org" {
			davePos = rc.TimelinePos
		}
	}
	if carolThread != "$m1" {
		t.Fatalf("carol receipt on $t1 got ThreadID=%q, want $m1", carolThread)
	}
	if davePos.IsZero() {
		t.Fatal("dave receipt on hidden $react missing TimelinePos")
	}

	// PaginateCached must return Bob's main receipt on $m2 (not shadowed by $t1)
	// and Dave's receipt on $react with non-zero TimelinePos.
	page, err := h.PaginateCached(ctx, sendTestRoom, database.TimelinePos{}, 50)
	if err != nil {
		t.Fatalf("PaginateCached: %v", err)
	}
	byUser := make(map[id.UserID]*database.Receipt)
	for _, list := range page.Receipts {
		for _, rc := range list {
			byUser[rc.UserID] = rc
		}
	}
	if rc := byUser["@bob:example.org"]; rc == nil || rc.EventID != "$m2" || rc.TimelinePos.IsZero() {
		t.Fatalf("paginated bob receipt = %+v, want $m2 with pos", rc)
	}
	if rc := byUser["@dave:example.org"]; rc == nil || rc.EventID != "$react" || rc.TimelinePos.IsZero() {
		t.Fatalf("paginated dave receipt = %+v, want $react with pos", rc)
	}
	if rc := byUser["@carol:example.org"]; rc != nil {
		t.Fatalf("paginated carol receipt = %+v, want nil (thread receipt excluded from main)", rc)
	}
}
