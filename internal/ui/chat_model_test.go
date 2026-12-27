// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestBuildChatTimelineModelHidesDeletedMessages(t *testing.T) {
	raw := []*state.Message{
		{EventID: "$root", IsRedacted: true},
		{EventID: "$deleted", IsRedacted: true},
		{EventID: "$keep"},
	}
	if shown := buildChatTimelineModel(chatTimelineSource{Raw: raw}); len(shown.Rows) != 3 {
		t.Fatalf("shown row count = %d, want 3", len(shown.Rows))
	}
	for _, src := range []chatTimelineSource{
		{Raw: raw, HideDeletedMessages: true, Threads: map[id.EventID]state.ThreadSummary{"$root": {Count: 2}}},
		{Raw: raw, HideDeletedMessages: true, ThreadRootID: "$root"},
	} {
		rows := buildChatTimelineModel(src).Rows
		if len(rows) != 2 || rows[0].Msg.EventID != "$root" || rows[1].Msg.EventID != "$keep" {
			t.Fatalf("thread %q rows = %+v, want $root and $keep", src.ThreadRootID, rows)
		}
	}
}

func receiptUsersOnRow(row chatRow) []id.UserID {
	snap := snapshotChatRow(row)
	if snap.Msg == nil {
		return nil
	}
	out := make([]id.UserID, len(snap.Msg.Receipts))
	for i, r := range snap.Msg.Receipts {
		out[i] = r.UserID
	}
	return out
}

func TestProjectChatReceiptsFoldsHiddenStatusAndFilteredEvents(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	raw := []*state.Message{
		{EventID: "$m1", TimelinePos: state.TimelinePos{Rank: 0, Seq: 10}, Sender: "@alice:example.org", Body: "one", Timestamp: t0},
		{EventID: "$m2", TimelinePos: state.TimelinePos{Rank: 0, Seq: 20}, Sender: "@alice:example.org", Body: "two", Timestamp: t0.Add(time.Minute)},
		{EventID: "$del", TimelinePos: state.TimelinePos{Rank: 0, Seq: 25}, Sender: "@alice:example.org", IsRedacted: true, Timestamp: t0.Add(2 * time.Minute)},
		{EventID: "$join", TimelinePos: state.TimelinePos{Rank: 0, Seq: 30}, Sender: "@dave:example.org", IsStatus: true, StatusKind: state.StatusMemberJoined, Timestamp: t0.Add(3 * time.Minute)},
		{EventID: "$ign", TimelinePos: state.TimelinePos{Rank: 0, Seq: 35}, Sender: "@eve:example.org", IsIgnored: true, Timestamp: t0.Add(4 * time.Minute)},
	}
	receipts := map[id.UserID]state.Receipt{
		// Older than window (seq 5 < 10): omitted.
		"@old:example.org": {UserID: "@old:example.org", EventID: "$m0", TimelinePos: state.TimelinePos{Rank: 0, Seq: 5}},
		// Hidden reaction after $m1 (seq 15): folds onto $m1.
		"@bob:example.org": {UserID: "@bob:example.org", EventID: "$react1", TimelinePos: state.TimelinePos{Rank: 0, Seq: 15}},
		// Redacted message $del (seq 25): on $del when visible, folds to $m2 when HideDeletedMessages=true.
		"@carol:example.org": {UserID: "@carol:example.org", EventID: "$del", TimelinePos: state.TimelinePos{Rank: 0, Seq: 25}},
		// Status event $join (seq 30): folds onto nearest preceding normal message (1A).
		"@dave:example.org": {UserID: "@dave:example.org", EventID: "$join", TimelinePos: state.TimelinePos{Rank: 0, Seq: 30}},
		// Trailing hidden edit after everything (seq 40): folds onto nearest preceding normal message.
		"@frank:example.org": {UserID: "@frank:example.org", EventID: "$edit", TimelinePos: state.TimelinePos{Rank: 0, Seq: 40}},
	}

	// With deleted messages visible and ignored messages hidden:
	m := buildChatTimelineModel(chatTimelineSource{
		Raw:             raw,
		HasReadReceipts: true,
		ReadReceipts:    receipts,
		IgnoredMode:     config.IgnoredMessagesHide,
	})
	if got := receiptUsersOnRow(m.Rows[m.EventToRow["$m1"]]); !slices.Equal(got, []id.UserID{"@bob:example.org"}) {
		t.Fatalf("$m1 receipts = %v, want [@bob:example.org]", got)
	}
	if got := receiptUsersOnRow(m.Rows[m.EventToRow["$m2"]]); len(got) != 0 {
		t.Fatalf("$m2 receipts = %v, want empty", got)
	}
	if got := receiptUsersOnRow(m.Rows[m.EventToRow["$del"]]); !slices.Equal(got, []id.UserID{"@carol:example.org", "@dave:example.org", "@frank:example.org"}) {
		t.Fatalf("$del receipts = %v, want [carol dave frank]", got)
	}

	// With HideDeletedMessages enabled, carol/dave/frank fold back onto $m2.
	mHidden := buildChatTimelineModel(chatTimelineSource{
		Raw:                 raw,
		HideDeletedMessages: true,
		HideJoinLeaves:      true,
		HasReadReceipts:     true,
		ReadReceipts:        receipts,
		IgnoredMode:         config.IgnoredMessagesHide,
	})
	if got := receiptUsersOnRow(mHidden.Rows[mHidden.EventToRow["$m2"]]); !slices.Equal(got, []id.UserID{"@carol:example.org", "@dave:example.org", "@frank:example.org"}) {
		t.Fatalf("hidden-deleted $m2 receipts = %v, want [carol dave frank]", got)
	}

	// Historical focused window (HasEndFooter=true) must NOT pull live-tail receipts
	// beyond maxWindowPos onto the window's bottom message.
	mFocused := buildChatTimelineModel(chatTimelineSource{
		Raw:             raw[:2], // seq 10..20
		FocusedSession:  1,
		HasEndFooter:    true,
		HasReadReceipts: true,
		ReadReceipts:    receipts,
	})
	if got := receiptUsersOnRow(mFocused.Rows[mFocused.EventToRow["$m1"]]); !slices.Equal(got, []id.UserID{"@bob:example.org"}) {
		t.Fatalf("focused $m1 receipts = %v, want [@bob:example.org]", got)
	}
	if got := receiptUsersOnRow(mFocused.Rows[mFocused.EventToRow["$m2"]]); len(got) != 0 {
		t.Fatalf("focused $m2 receipts = %v, want empty (seq 25/30/40 are newer than focused window)", got)
	}

	// Thread view must never project main-timeline receipts.
	mThread := buildChatTimelineModel(chatTimelineSource{
		Raw:             raw[:2],
		ThreadRootID:    "$m1",
		HasReadReceipts: true,
		ReadReceipts:    receipts,
	})
	if got := receiptUsersOnRow(mThread.Rows[mThread.EventToRow["$m1"]]); len(got) != 0 {
		t.Fatalf("thread $m1 receipts = %v, want empty", got)
	}

	// Detached /context rows (zero TimelinePos) fall back to exact EventID matching.
	detached := []*state.Message{
		{EventID: "$ctx1", Sender: "@alice:example.org", Body: "ctx", Timestamp: t0},
	}
	mDetached := buildChatTimelineModel(chatTimelineSource{
		Raw:             detached,
		FocusedSession:  2,
		HasReadReceipts: true,
		ReadReceipts: map[id.UserID]state.Receipt{
			"@bob:example.org": {UserID: "@bob:example.org", EventID: "$ctx1"},
		},
	})
	if got := receiptUsersOnRow(mDetached.Rows[mDetached.EventToRow["$ctx1"]]); !slices.Equal(got, []id.UserID{"@bob:example.org"}) {
		t.Fatalf("detached $ctx1 receipts = %v, want [@bob:example.org]", got)
	}
}
