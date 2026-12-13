// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestIsValidSpaceOrder(t *testing.T) {
	tests := []struct {
		order string
		want  bool
	}{
		{"", false},
		{"a", true},
		{" ", true},
		{"~", true},
		{strings.Repeat("a", 50), true},
		{strings.Repeat("a", 51), false},
		{strings.Repeat(" ", 50), true},
		{strings.Repeat("~", 50), true},
		{"\x1f", false},
		{"a\x1f", false},
		{"\x20", true},
		{"\x7e", true},
		{"\x7f", false},
		{"a\x7fb", false},
		{"é", false},
		{"空间", false},
		{"a\x00", false},
	}
	for _, tt := range tests {
		if got := IsValidSpaceOrder(tt.order); got != tt.want {
			t.Errorf("IsValidSpaceOrder(%q) = %v, want %v", tt.order, got, tt.want)
		}
	}
}

func checkGeneratedOrder(t *testing.T, order string) {
	t.Helper()
	if !IsValidSpaceOrder(order) {
		t.Fatalf("generated invalid order %q", order)
	}
	if order[len(order)-1] == ' ' {
		t.Fatalf("generated order %q ends in a space", order)
	}
}

func TestSpaceOrderBetween(t *testing.T) {
	spaces50 := strings.Repeat(" ", 50)
	tildes50 := strings.Repeat("~", 50)
	tests := []struct {
		lo, hi string
		ok     bool
	}{
		{"", "", true},
		{"a", "b", true},
		{"a", "c", true},
		{"a", "", true},
		{"", "a", true},
		{"a", "a", false},
		{"b", "a", false},
		// Nothing sorts strictly between a string and itself plus a space.
		{"a", "a ", false},
		{"a", "a  ", false},
		{" ", "  ", false},
		{" ", "!", true},
		{"", " ", false},
		{"", spaces50, false},
		{spaces50, "", true},
		{tildes50, "", false},
		{"", tildes50, true},
		{strings.Repeat("~", 49), tildes50, true},
		{"a" + strings.Repeat("~", 49), "b", false},
		{"a" + strings.Repeat("~", 49), "b5", true},
		{"a" + strings.Repeat("~", 49), "b ", true},
		{"a ", "a!", true},
		{"a", "a!", true},
		{"a", "a! ", true},
		{"abc ", "abd", true},
		{strings.Repeat("m", 50), strings.Repeat("m", 49) + "n", false},
		{strings.Repeat("m", 49) + "l", strings.Repeat("m", 50), false},
		{strings.Repeat("m", 48) + "l", strings.Repeat("m", 50), true},
	}
	for _, tt := range tests {
		got, ok := spaceOrderBetween(tt.lo, tt.hi)
		if ok != tt.ok {
			t.Errorf("between(%q, %q) ok = %v (%q), want %v", tt.lo, tt.hi, ok, got, tt.ok)
			continue
		}
		if !ok {
			continue
		}
		checkGeneratedOrder(t, got)
		if got <= tt.lo || (tt.hi != "" && got >= tt.hi) {
			t.Errorf("between(%q, %q) = %q, not strictly between", tt.lo, tt.hi, got)
		}
	}
}

func randomOrder(r *rand.Rand, alphabet string, maxLen int) string {
	b := make([]byte, 1+r.IntN(maxLen))
	for i := range b {
		b[i] = alphabet[r.IntN(len(alphabet))]
	}
	return string(b)
}

func TestSpaceOrderBetweenRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	alphabets := []string{" !\"}~", " ", "~", " ~", "!#%'", " !"}
	for range 20000 {
		alpha := alphabets[r.IntN(len(alphabets))]
		maxLen := []int{3, 50}[r.IntN(2)]
		a, b := randomOrder(r, alpha, maxLen), randomOrder(r, alpha, maxLen)
		if r.IntN(8) == 0 {
			b = ""
		}
		if r.IntN(8) == 0 {
			a = ""
		}
		got, ok := spaceOrderBetween(a, b)
		least, exists := leastOrderAbove(a)
		exists = exists && (b == "" || least < b)
		if ok != exists {
			t.Fatalf("between(%q, %q) ok = %v, but %q says %v", a, b, ok, least, exists)
		}
		if !ok {
			continue
		}
		checkGeneratedOrder(t, got)
		if got <= a || (b != "" && got >= b) {
			t.Fatalf("between(%q, %q) = %q, not strictly between", a, b, got)
		}
	}
}

// leastOrderAbove is the smallest valid order above lo that does not end in
// a space, so an order fits between lo and hi exactly when it is below hi.
func leastOrderAbove(lo string) (string, bool) {
	if len(lo) < 50 {
		return lo + strings.Repeat(" ", 49-len(lo)) + "!", true
	}
	for j := len(lo) - 1; j >= 0; j-- {
		if lo[j] < '~' {
			return lo[:j] + string(lo[j]+1), true
		}
	}
	return "", false
}

func roomIDs(items []SpaceOrderItem) []id.RoomID {
	out := make([]id.RoomID, len(items))
	for i, it := range items {
		out[i] = it.RoomID
	}
	return out
}

func sortSpaceItems(items []SpaceOrderItem) {
	slices.SortFunc(items, func(a, b SpaceOrderItem) int {
		return compareSpaceOrder(a.Order, a.ordered(), a.RoomID, b.Order, b.ordered(), b.RoomID)
	})
}

// moveAndCheck plans the move, applies it the way the store would, and
// checks the rail then reads exactly as the user dropped it.
func moveAndCheck(t *testing.T, items []SpaceOrderItem, from, to int) ([]SpaceOrderItem, []SpaceOrderUpdate) {
	t.Helper()
	want := slices.Clone(roomIDs(items))
	moved := want[from]
	want = slices.Delete(want, from, from+1)
	want = slices.Insert(want, to, moved)

	updates := PlanSpaceOrderMove(items, from, to)
	if from != to && len(updates) == 0 {
		t.Fatalf("move %d->%d gave no updates", from, to)
	}
	next := slices.Clone(items)
	seen := make(map[id.RoomID]bool)
	for _, u := range updates {
		checkGeneratedOrder(t, u.Order)
		if seen[u.RoomID] {
			t.Fatalf("room %s updated twice", u.RoomID)
		}
		seen[u.RoomID] = true
		i := slices.IndexFunc(next, func(it SpaceOrderItem) bool { return it.RoomID == u.RoomID })
		if i < 0 {
			t.Fatalf("update for unknown room %s", u.RoomID)
		}
		next[i].Order, next[i].HasOrder = u.Order, true
	}
	sortSpaceItems(next)
	if got := roomIDs(next); !slices.Equal(got, want) {
		t.Fatalf("move %d->%d of %v: got %v, want %v (updates %v)", from, to, items, got, want, updates)
	}
	return next, updates
}

func ordered(rid, order string) SpaceOrderItem {
	return SpaceOrderItem{RoomID: id.RoomID(rid), Order: order, HasOrder: true}
}

func unordered(rid string) SpaceOrderItem {
	return SpaceOrderItem{RoomID: id.RoomID(rid)}
}

func TestPlanSpaceOrderMoveSingleWrite(t *testing.T) {
	items := []SpaceOrderItem{ordered("!a", "B"), ordered("!b", "D"), ordered("!c", "F"), ordered("!d", "H")}
	for _, mv := range [][2]int{{3, 0}, {0, 3}, {0, 2}, {3, 1}, {1, 2}, {2, 1}} {
		_, updates := moveAndCheck(t, items, mv[0], mv[1])
		if len(updates) != 1 || updates[0].RoomID != items[mv[0]].RoomID {
			t.Errorf("move %v: updates %v, want one write for the moved space", mv, updates)
		}
	}
	if got := PlanSpaceOrderMove(items, 1, 1); got != nil {
		t.Errorf("no-op move gave %v", got)
	}
	for _, mv := range [][2]int{{-1, 0}, {0, 4}, {4, 0}} {
		if got := PlanSpaceOrderMove(items, mv[0], mv[1]); got != nil {
			t.Errorf("out of range move %v gave %v", mv, got)
		}
	}
}

func TestPlanSpaceOrderMoveAmongUnordered(t *testing.T) {
	items := []SpaceOrderItem{ordered("!x", "M"), ordered("!y", "N"), unordered("!u1"), unordered("!u2"), unordered("!u3")}

	// Dropped below unordered spaces: those above it get orders, the rest stay.
	_, updates := moveAndCheck(t, items, 0, 3)
	got := make([]id.RoomID, 0, len(updates))
	for _, u := range updates {
		got = append(got, u.RoomID)
	}
	slices.Sort(got)
	if want := []id.RoomID{"!u1", "!u2", "!x"}; !slices.Equal(got, want) {
		t.Fatalf("updated %v, want %v", got, want)
	}
	for _, u := range updates {
		if u.Order <= "N" {
			t.Errorf("%s got %q, want above the ordered space it follows", u.RoomID, u.Order)
		}
	}

	// Moving an unordered space to the top only orders that space.
	if _, updates := moveAndCheck(t, items, 4, 0); len(updates) != 1 || updates[0].RoomID != "!u3" {
		t.Fatalf("updates %v, want only !u3", updates)
	}
	// Directly below the last ordered space, likewise.
	if _, updates := moveAndCheck(t, items, 4, 2); len(updates) != 1 || updates[0].RoomID != "!u3" {
		t.Fatalf("updates %v, want only !u3", updates)
	}

	none := []SpaceOrderItem{unordered("!a"), unordered("!b"), unordered("!c"), unordered("!d")}
	if _, updates := moveAndCheck(t, none, 3, 0); len(updates) != 1 {
		t.Fatalf("updates %v, want one", updates)
	}
	if _, updates := moveAndCheck(t, none, 0, 3); len(updates) != 4 {
		t.Fatalf("updates %v, want every space above the drop and the moved one", updates)
	}
	// The ordered spaces get room to spare on both sides.
	_, updates = moveAndCheck(t, none, 0, 2)
	for _, u := range updates {
		if len(u.Order) > 1 {
			t.Errorf("first orders should be one byte, got %q", u.Order)
		}
	}
}

func TestPlanSpaceOrderMoveSameGapRepeatedly(t *testing.T) {
	const moves = 200
	movers := spreadSpaceOrders("B", "", moves)
	items := []SpaceOrderItem{ordered("!a", "A"), ordered("!b", "B")}
	for i, o := range movers {
		items = append(items, ordered(fmt.Sprintf("!m%03d", i), o))
	}
	for i := range moves {
		// The last space always lands right below the first one, halving the
		// same gap each time.
		var updates []SpaceOrderUpdate
		items, updates = moveAndCheck(t, items, len(items)-1, 1)
		if len(updates) != 1 {
			t.Fatalf("move %d took %d writes, want 1", i, len(updates))
		}
	}
	longest := 0
	for _, it := range items {
		longest = max(longest, len(it.Order))
	}
	if longest > 50 {
		t.Fatalf("order of %d bytes", longest)
	}
}

func TestPlanSpaceOrderMoveRepeatedTightGap(t *testing.T) {
	items := []SpaceOrderItem{ordered("!a", "A"), ordered("!b", "B"), ordered("!c", "C")}
	writes := 0
	for range 1000 {
		var updates []SpaceOrderUpdate
		// The last space keeps going between the first two.
		items, updates = moveAndCheck(t, items, 2, 1)
		writes += len(updates)
	}
	// Exhausting the 50 bytes forces a few local rebalances, not a write per space each time.
	if writes > 1100 {
		t.Fatalf("%d writes for 1000 moves", writes)
	}
}

func TestPlanSpaceOrderMoveDuplicates(t *testing.T) {
	items := []SpaceOrderItem{ordered("!a", "m"), ordered("!b", "m"), ordered("!c", "m"), ordered("!d", "z"), unordered("!e")}
	sortSpaceItems(items)
	next, updates := moveAndCheck(t, items, 3, 1)
	if len(updates) >= len(items) {
		t.Errorf("rebalance rewrote %d of %d spaces", len(updates), len(items))
	}
	if _, updates := moveAndCheck(t, next, 4, 2); len(updates) == 0 {
		t.Fatal("expected writes")
	}
	moveAndCheck(t, items, 0, 2)
	moveAndCheck(t, items, 2, 0)
	moveAndCheck(t, items, 4, 1)
}

func TestPlanSpaceOrderMoveExtremes(t *testing.T) {
	spaces := strings.Repeat(" ", 50)
	tildes := strings.Repeat("~", 50)

	items := []SpaceOrderItem{ordered("!a", spaces), ordered("!b", tildes), unordered("!c")}
	if _, updates := moveAndCheck(t, items, 2, 0); len(updates) != 2 {
		t.Errorf("before the lowest order: updates %v, want the moved space and its neighbour", updates)
	}
	moveAndCheck(t, items, 0, 2)
	moveAndCheck(t, items, 2, 1)
	moveAndCheck(t, items, 1, 0)

	full := []SpaceOrderItem{ordered("!a", tildes), ordered("!b", tildes), ordered("!c", tildes), unordered("!d")}
	moveAndCheck(t, full, 3, 0)
	moveAndCheck(t, full, 3, 2)
	moveAndCheck(t, full, 0, 3)
	moveAndCheck(t, full, 1, 0)

	low := []SpaceOrderItem{ordered("!a", spaces), ordered("!b", spaces), ordered("!c", spaces)}
	moveAndCheck(t, low, 2, 0)
	moveAndCheck(t, low, 0, 2)

	trailing := []SpaceOrderItem{ordered("!a", "a"), ordered("!b", "a "), ordered("!c", "a  "), ordered("!d", "b")}
	moveAndCheck(t, trailing, 3, 1)
	moveAndCheck(t, trailing, 0, 2)
}

func TestPlanSpaceOrderMoveUnsortedInput(t *testing.T) {
	// Not in rail order: the plan still lands exactly on the requested order.
	items := []SpaceOrderItem{ordered("!a", "z"), unordered("!b"), ordered("!c", "a"), ordered("!d", "a")}
	updates := PlanSpaceOrderMove(items, 0, 3)
	next := slices.Clone(items)
	for _, u := range updates {
		checkGeneratedOrder(t, u.Order)
		i := slices.IndexFunc(next, func(it SpaceOrderItem) bool { return it.RoomID == u.RoomID })
		next[i].Order, next[i].HasOrder = u.Order, true
	}
	sortSpaceItems(next)
	if got, want := roomIDs(next), []id.RoomID{"!b", "!c", "!d", "!a"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPlanSpaceOrderMoveRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	pool := []string{" ", "  ", "!", "a", "a ", "a!", "m", "m", "~", "~~", strings.Repeat(" ", 50), strings.Repeat("~", 50), strings.Repeat("m", 50)}
	for round := range 300 {
		n := 1 + r.IntN(14)
		items := make([]SpaceOrderItem, n)
		for i := range items {
			rid := fmt.Sprintf("!r%02d", i)
			switch r.IntN(4) {
			case 0:
				items[i] = unordered(rid)
			case 1:
				items[i] = ordered(rid, randomOrder(r, " !mz~", 50))
			default:
				items[i] = ordered(rid, pool[r.IntN(len(pool))])
			}
		}
		sortSpaceItems(items)
		for range 40 {
			if n < 2 {
				break
			}
			from, to := r.IntN(n), r.IntN(n)
			if from == to {
				continue
			}
			t.Run("", func(t *testing.T) {
				items, _ = moveAndCheck(t, items, from, to)
			})
			if t.Failed() {
				t.Fatalf("round %d", round)
			}
		}
	}
}
