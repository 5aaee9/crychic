// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestBuildChatTimelineModelCompactionAndStatusGroups(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!model:example.org")
	alice := id.UserID("@alice:example.org")
	bob := id.UserID("@bob:example.org")

	raw := []*state.Message{
		// 4 consecutive status events -> collapse into 1 chatRowStatusGroup.
		{EventID: "$s1", RoomID: rid, Sender: alice, Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
		{EventID: "$s2", RoomID: rid, Sender: alice, Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
		{EventID: "$s3", RoomID: rid, Sender: alice, Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberInvited},
		{EventID: "$s4", RoomID: rid, Sender: bob, Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
		// Normal message group: chained follow-ups < 2 min apart stay grouped, >= 2 min gap breaks group, reply breaks group.
		{EventID: "$m0", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(time.Minute), Body: "zero"},
		{EventID: "$m1", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(2 * time.Minute), Body: "one"},
		{EventID: "$m2", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(3*time.Minute + 30*time.Second), Body: "two-chains-past-2m-from-head"},
		{EventID: "$m3", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(5*time.Minute + 30*time.Second), Body: "three-2m-after-prev"},
		{EventID: "$m4", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(5*time.Minute + 32*time.Second), Body: "four-reply", ReplyTo: &state.ReplyRef{EventID: "$m0"}},
		{EventID: "$m5", RoomID: rid, Sender: alice, SenderName: "Alice", Timestamp: t0.Add(5*time.Minute + 33*time.Second), Body: "five-under-reply"},
		// Another sender breaks the group even within 2 min.
		{EventID: "$b0", RoomID: rid, Sender: bob, SenderName: "Bob", Timestamp: t0.Add(5*time.Minute + 34*time.Second), Body: "six-other-sender"},
		// 3 consecutive status events stay uncollapsed.
		{EventID: "$t1", RoomID: rid, Sender: bob, Timestamp: t0.Add(6 * time.Minute), IsStatus: true, StatusKind: state.StatusTopicChanged},
		{EventID: "$t2", RoomID: rid, Sender: bob, Timestamp: t0.Add(6*time.Minute + time.Second), IsStatus: true, StatusKind: state.StatusRoomNameChanged},
		{EventID: "$t3", RoomID: rid, Sender: bob, Timestamp: t0.Add(6*time.Minute + 2*time.Second), IsStatus: true, StatusKind: state.StatusAvatarChanged},
		// Pending message with transaction ID.
		{EventID: "~local1", TransactionID: "tx1", RoomID: rid, Sender: bob, SenderName: "Bob", Timestamp: t0.Add(7 * time.Minute), Body: "sending", IsPending: true},
	}

	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	// 1 collapsed status group + 7 normal + 3 single status + 1 pending = 12 rows.
	if got := m.Len(); got != 12 {
		t.Fatalf("Len() = %d, want 12", got)
	}

	sg := m.Rows[0]
	if sg.Kind != chatRowStatusGroup || sg.Key != "status-group:$s1" || len(sg.StatusItems) != 4 {
		t.Fatalf("row 0 = %+v, want status-group:$s1 with 4 items", sg)
	}
	if sg.AnchorEventID != "$s1" || sg.ReadEventID != "$s4" || sg.ReadMsg != raw[3] {
		t.Fatalf("status group real IDs = (anchor=%q, read=%q), want ($s1, $s4)", sg.AnchorEventID, sg.ReadEventID)
	}
	if sg.GroupHead != -1 || sg.Compact {
		t.Fatalf("status group head/compact = (%d, %v), want (-1, false)", sg.GroupHead, sg.Compact)
	}
	// Every collapsed member ID AND legacy synthetic ID resolve to row 0.
	for _, evID := range []id.EventID{"$s1", "$s2", "$s3", "$s4", "status-group:$s1"} {
		if idx := m.IndexByEventID(evID); idx != 0 {
			t.Errorf("IndexByEventID(%q) = %d, want 0", evID, idx)
		}
	}

	// Verify compaction & GroupHead for $m0..$m5 and $b0 (rows 1..7).
	wantCompact := []bool{false, true, true, false, false, true, false}
	wantHead := []int{1, 1, 1, 4, 5, 5, 7}
	for i := range wantCompact {
		r := m.Rows[1+i]
		if r.Kind != chatRowMessage || r.Compact != wantCompact[i] || r.GroupHead != wantHead[i] {
			t.Errorf("row %d (%s): kind=%d compact=%v head=%d, want compact=%v head=%d",
				1+i, r.Key, r.Kind, r.Compact, r.GroupHead, wantCompact[i], wantHead[i])
		}
	}

	// Verify 3 single status rows (rows 8..10).
	for i := 8; i <= 10; i++ {
		if m.Rows[i].Kind != chatRowStatus || m.Rows[i].GroupHead != -1 {
			t.Errorf("row %d = %+v, want single chatRowStatus", i, m.Rows[i])
		}
	}

	// Verify pending message uses txn key and does not expose ~local as persistable ID.
	pend := m.Rows[11]
	if pend.Key != "txn:tx1" || pend.AnchorEventID != "" || pend.ReadEventID != "" || pend.GroupHead != 11 {
		t.Errorf("pending row = %+v, want key=txn:tx1, empty persistable IDs, head=11", pend)
	}
}

func TestChatRowSnapshotIsolatesInPlaceMutation(t *testing.T) {
	msg := &state.Message{
		EventID:   "$m1",
		RoomID:    "!r:example.org",
		Sender:    "@a:example.org",
		Body:      "hello",
		ReplyTo:   &state.ReplyRef{EventID: "$m0", Snippet: "orig"},
		Reactions: []state.Reaction{{Key: "👍", Count: 1}},
		Receipts:  []state.Receipt{{UserID: "@b:example.org", EventID: "$m1"}},
	}
	row := chatRow{Key: "$m1", Kind: chatRowMessage, Msg: msg, GroupHead: 0}
	snapBefore := snapshotChatRow(row)

	// Mutate original message in place (as matrix/state packages do).
	msg.Body = "edited"
	msg.IsEdited = true
	msg.ReplyTo.Snippet = "resolved"
	msg.Reactions[0].Count = 2
	msg.Receipts = append(msg.Receipts, state.Receipt{UserID: "@c:example.org", EventID: "$m1"})

	snapAfter := snapshotChatRow(row)
	if chatRowSnapshotEqual(snapBefore, snapAfter) {
		t.Fatal("expected snapshot equality to detect in-place message mutations")
	}
	if snapBefore.Msg.Body != "hello" || snapBefore.Msg.ReplyTo.Snippet != "orig" ||
		snapBefore.Msg.Reactions[0].Count != 1 || len(snapBefore.Msg.Receipts) != 1 {
		t.Fatalf("in-place mutation leaked into prior snapshot: %+v", snapBefore.Msg)
	}
	if !chatRowSnapshotEqual(snapAfter, snapshotChatRow(row)) {
		t.Fatal("identical snapshots must compare equal")
	}
}

func TestChatLayoutFenwickMatchesBruteForce(t *testing.T) {
	const n = 250
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!fenwick:example.org")
	raw := make([]*state.Message, n)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    id.UserID(fmt.Sprintf("@u%d:example.org", i%5)),
			Timestamp: t0.Add(time.Duration(i) * time.Minute),
			Body:      fmt.Sprintf("msg %d", i),
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	l := newChatLayout()
	l.SetViewport(800, 600)
	l.SetModel(m, true)

	checkBruteForce := func(step string) {
		t.Helper()
		expected := make([]core.Points, n)
		var y float64 = float64(chatPadTop)
		for i := 0; i < n; i++ {
			expected[i] = core.Points(y)
			if got := l.OffsetAt(i); math.Abs(float64(got-expected[i])) > 0.05 {
				t.Fatalf("%s: OffsetAt(%d) = %.3f, want %.3f", step, i, got, expected[i])
			}
			y += float64(l.RowHeight(i))
		}
		wantTotal := core.Points(y) + chatPadBottom
		if math.Abs(float64(l.TotalHeight()-wantTotal)) > 0.05 {
			t.Fatalf("%s: TotalHeight() = %.3f, want %.3f", step, l.TotalHeight(), wantTotal)
		}
		// Exact self-consistency: every row's own OffsetAt(i) must map back to i.
		for i := 0; i < n; i++ {
			if got := l.IndexAtY(l.OffsetAt(i)); got != i {
				t.Fatalf("%s: IndexAtY(OffsetAt(%d)=%.3f) = %d, want %d", step, i, l.OffsetAt(i), got, i)
			}
		}
		// Spot-check IndexAtY against linear scan at edges, middles, and out-of-range.
		probes := []core.Points{-10, 0, chatPadTop, wantTotal, wantTotal + 100}
		for i := 0; i < n; i += 17 {
			probes = append(probes, expected[i], expected[i]+l.RowHeight(i)*0.5, expected[i]+l.RowHeight(i)-0.01)
		}
		for _, q := range probes {
			wantIdx := n - 1
			if q <= expected[0] {
				wantIdx = 0
			} else {
				for i := 0; i < n; i++ {
					bottom := core.Points(y)
					if i+1 < n {
						bottom = expected[i+1]
					}
					if bottom > q {
						wantIdx = i
						break
					}
				}
			}
			if gotIdx := l.IndexAtY(q); gotIdx != wantIdx {
				t.Fatalf("%s: IndexAtY(%.3f) = %d, want %d", step, q, gotIdx, wantIdx)
			}
		}
	}

	checkBruteForce("initial")

	rng := rand.New(rand.NewPCG(42, 99))
	for step := 0; step < 300; step++ {
		idx := rng.IntN(n)
		h := core.Points(20 + rng.Float32()*240)
		l.MeasureRow(m.Rows[idx].Key, h)
		if step%50 == 49 {
			checkBruteForce(fmt.Sprintf("step-%d", step))
		}
	}
}

func TestChatLayoutWindowGroupKeyRetentionAndHeightInvalidation(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	rid := id.RoomID("!layout:example.org")
	alice := id.UserID("@alice:example.org")
	msg := func(evID id.EventID, at time.Duration) *state.Message {
		return &state.Message{EventID: evID, RoomID: rid, Sender: alice, Timestamp: t0.Add(at), Body: string(evID)}
	}

	l := newChatLayout()
	l.SetViewport(800, 600)

	m1 := buildChatTimelineModel(chatTimelineSource{
		RoomID: rid,
		Raw:    []*state.Message{msg("$a0", time.Minute), msg("$a1", time.Minute+time.Second)},
	})
	l.SetModel(m1, true)
	l.MeasureRow("$a0", 80)
	w1 := l.ComputeWindow(0)
	if len(w1.Groups) != 1 || w1.Groups[0].Key != "$a0" || w1.Groups[0].HeadIdx != 0 {
		t.Fatalf("w1.Groups = %+v, want 1 group keyed $a0 head 0", w1.Groups)
	}

	// Prepending $p0 into the same 2-minute group must keep box key "$a0", so
	// the rows already shown are not remounted, and drop $a0's stale non-compact
	// height since $a0 became compact.
	m2 := buildChatTimelineModel(chatTimelineSource{
		RoomID: rid,
		Raw:    []*state.Message{msg("$p0", 0), msg("$a0", time.Minute), msg("$a1", time.Minute+time.Second)},
	})
	l.SetModel(m2, false)
	if _, stillCached := l.heights["$a0"]; stillCached {
		t.Fatal("expected $a0 cached height to be dropped after transitioning from head to compact")
	}
	if l.RowHeight(1) >= l.RowHeight(0) {
		t.Fatalf("estimated compact row height %.1f, want less than head row height %.1f", l.RowHeight(1), l.RowHeight(0))
	}
	w2 := l.ComputeWindow(0)
	if len(w2.Groups) != 1 || w2.Groups[0].Key != "$a0" || w2.Groups[0].HeadIdx != 0 ||
		!slices.Equal(w2.Groups[0].RowIndices, []int{0, 1, 2}) {
		t.Fatalf("w2.Groups = %+v, want box $a0 with head 0 and rows [0 1 2]", w2.Groups)
	}

	// Width change keeps mounted heights and drops unmounted heights.
	l.MeasureRow("$p0", 77)
	l.heights["$unmounted"] = 99
	widthChanged, _ := l.SetViewport(600, 600)
	if !widthChanged {
		t.Fatal("expected widthChanged=true")
	}
	if l.heights["$p0"] != 77 {
		t.Fatalf("mounted height lost on width change: got %.1f, want 77", l.heights["$p0"])
	}
	if _, ok := l.heights["$unmounted"]; ok {
		t.Fatal("unmounted height was not dropped on width change")
	}
}

func BenchmarkChatLayoutMeasureRow(b *testing.B) {
	const n = 5000
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!bench:example.org")
	raw := make([]*state.Message, n)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    "@a:example.org",
			Timestamp: t0.Add(time.Duration(i) * time.Minute),
			Body:      "benchmark message body",
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	l := newChatLayout()
	l.SetViewport(800, 600)
	l.SetModel(m, true)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		idx := i % n
		l.MeasureRow(m.Rows[idx].Key, core.Points(44+(i%50)))
	}
}

func BenchmarkBuildChatTimelineModel(b *testing.B) {
	const n = 5000
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!bench-model:example.org")
	raw := make([]*state.Message, n)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    id.UserID(fmt.Sprintf("@u%d:example.org", i%7)),
			Timestamp: t0.Add(time.Duration(i*30) * time.Second),
			Body:      "benchmark message body",
			IsStatus:  i%50 < 6,
		}
	}
	src := chatTimelineSource{RoomID: rid, Raw: raw}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = buildChatTimelineModel(src)
	}
}

func TestChatLayoutReservesPeekedLinkPreview(t *testing.T) {
	rid := id.RoomID("!peek:example.org")
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	raw := []*state.Message{
		{EventID: "$a", RoomID: rid, Sender: "@a:example.org", Timestamp: t0, Body: "https://example.org", PreviewURL: "https://example.org"},
		{EventID: "$b", RoomID: rid, Sender: "@b:example.org", Timestamp: t0.Add(time.Hour), Body: "https://example.org", PreviewURL: "https://example.org"},
	}
	raw[1].PreviewURL = "https://example.com"
	height := func(allowed bool, peek func(string) bool) core.Points {
		l := newChatLayout()
		l.peekLinkPreview = peek
		l.SetViewport(800, 600)
		l.SetModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, URLPreviews: allowed}), true)
		return l.totalH
	}
	cachedB := func(u string) bool { return u == "https://example.com" }
	plain := height(true, nil)

	if got := height(true, cachedB) - plain; got != linkPreviewRowHeight {
		t.Fatalf("height difference = %v, want one card %v", got, linkPreviewRowHeight)
	}
	// A room that shows no homeserver previews, an encrypted one not opted
	// in, must not reserve a cached card the row never renders.
	if got := height(false, cachedB); got != plain {
		t.Fatalf("disallowed room height = %v, want %v", got, plain)
	}
}

func TestBuildChatTimelineModelHidesJoinLeaves(t *testing.T) {
	rid := id.RoomID("!room:example.org")
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	status := func(eventID id.EventID, sender id.UserID, kind state.StatusKind, at int) *state.Message {
		return &state.Message{EventID: eventID, RoomID: rid, Sender: sender, IsStatus: true, StatusKind: kind, Timestamp: now.Add(time.Duration(at) * time.Second)}
	}
	raw := []*state.Message{
		status("$join1", "@alice:example.org", state.StatusMemberJoined, 0),
		status("$leave", "@bob:example.org", state.StatusMemberLeft, 1),
		status("$kick", "@alice:example.org", state.StatusMemberKicked, 2),
		status("$join2", "@carol:example.org", state.StatusMemberJoined, 3),
		status("$join3", "@dave:example.org", state.StatusMemberJoined, 4),
	}
	shown := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	if len(shown.Rows) != 1 || shown.Rows[0].Kind != chatRowStatusGroup || len(shown.Rows[0].StatusItems) != len(raw) {
		t.Fatalf("shown rows = %+v, want one group of %d", shown.Rows, len(raw))
	}
	hidden := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, HideJoinLeaves: true})
	if len(hidden.Rows) != 1 || hidden.Rows[0].Kind != chatRowStatus || hidden.Rows[0].Msg.EventID != "$kick" {
		t.Fatalf("hidden rows = %+v, want only the kick", hidden.Rows)
	}
}
