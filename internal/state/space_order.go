// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"slices"

	"maunium.net/go/mautrix/id"
)

// Space order strings (MSC3230) are compared byte by byte, so they are
// treated here as digit strings over the 95 printable ASCII characters,
// where a shorter string sorts before every string it is a prefix of.
const (
	spaceOrderMin    = 0x20
	spaceOrderMax    = 0x7E
	spaceOrderMaxLen = 50
	spaceOrderDigits = spaceOrderMax - spaceOrderMin + 1
)

// IsValidSpaceOrder reports whether order is a usable MSC3230 order: 1 to 50
// bytes, each between 0x20 and 0x7E.
func IsValidSpaceOrder(order string) bool {
	if len(order) == 0 || len(order) > spaceOrderMaxLen {
		return false
	}
	for i := 0; i < len(order); i++ {
		if order[i] < spaceOrderMin || order[i] > spaceOrderMax {
			return false
		}
	}
	return true
}

// compareSpaceOrder orders top-level spaces the MSC3230 way, and a space's
// children the same way: those with an order first, by order, then the rest;
// ties fall back to the room ID.
func compareSpaceOrder(aOrder string, aHas bool, aID id.RoomID, bOrder string, bHas bool, bID id.RoomID) int {
	switch {
	case aHas && !bHas:
		return -1
	case !aHas && bHas:
		return 1
	case aHas:
		if c := cmp.Compare(aOrder, bOrder); c != 0 {
			return c
		}
	}
	return cmp.Compare(aID, bID)
}

// SpaceOrderItem is one top-level space, or one child of a space, with the
// order that places it.
type SpaceOrderItem struct {
	RoomID   id.RoomID
	Order    string
	HasOrder bool
}

func (it SpaceOrderItem) ordered() bool { return it.HasOrder && IsValidSpaceOrder(it.Order) }

// SpaceOrderUpdate is an order to write for one space or space child.
type SpaceOrderUpdate struct {
	RoomID id.RoomID
	Order  string
}

// PlanSpaceOrderMove returns the fewest order writes that move items[fromIdx]
// to toIdx, given items in their current order. Applying the updates and
// sorting with compareSpaceOrder yields exactly the moved sequence.
func PlanSpaceOrderMove(items []SpaceOrderItem, fromIdx, toIdx int) []SpaceOrderUpdate {
	n := len(items)
	if fromIdx < 0 || fromIdx >= n || toIdx < 0 || toIdx >= n || fromIdx == toIdx {
		return nil
	}
	seq := make([]SpaceOrderItem, 0, n)
	seq = append(seq, items[:fromIdx]...)
	seq = append(seq, items[fromIdx+1:]...)
	seq = slices.Insert(seq, toIdx, items[fromIdx])
	t := toIdx
	ordered := func(i int) bool { return i != t && seq[i].ordered() }

	// Ordered spaces always sort before unordered ones, so dropping the space
	// below an unordered one means every unordered space above it needs an
	// order too.
	l0, r0 := t, t
	for i := 0; i < t; i++ {
		if !ordered(i) {
			l0 = i
			break
		}
	}
	// Spaces below that already have orders are only rewritten when the gap
	// around the drop point is too tight.
	rMax := r0
	for rMax+1 < n && ordered(rMax+1) {
		rMax++
	}

	fit := func(l, r int) []string {
		lo, hi := "", ""
		if l > 0 {
			lo = seq[l-1].Order
		}
		if r+1 < n && ordered(r+1) {
			hi = seq[r+1].Order
		}
		return spreadSpaceOrders(lo, hi, r-l+1)
	}
	var keys []string
	var wl int
search:
	for size := r0 - l0 + 1; size <= rMax+1; size++ {
		for l := l0; l >= 0; l-- {
			r := l + size - 1
			if r < r0 {
				break
			}
			if r > rMax {
				continue
			}
			if keys = fit(l, r); keys != nil {
				wl = l
				break search
			}
		}
	}

	var updates []SpaceOrderUpdate
	for i, key := range keys {
		it := seq[wl+i]
		if wl+i == t || !it.ordered() || it.Order != key {
			updates = append(updates, SpaceOrderUpdate{RoomID: it.RoomID, Order: key})
		}
	}
	if keys != nil && spaceOrderPlanHolds(seq, updates) {
		return updates
	}
	// Only reached when items was not in rail order to begin with.
	return renumberSpaceOrders(seq)
}

func renumberSpaceOrders(seq []SpaceOrderItem) []SpaceOrderUpdate {
	keys := spreadSpaceOrders("", "", len(seq))
	if keys == nil || len(keys) < len(seq) {
		return nil
	}
	var updates []SpaceOrderUpdate
	for i, it := range seq {
		if !it.ordered() || it.Order != keys[i] {
			updates = append(updates, SpaceOrderUpdate{RoomID: it.RoomID, Order: keys[i]})
		}
	}
	return updates
}

// spaceOrderPlanHolds reports whether applying updates makes seq the sorted
// order with every written order valid.
func spaceOrderPlanHolds(seq []SpaceOrderItem, updates []SpaceOrderUpdate) bool {
	applied := slices.Clone(seq)
	for _, u := range updates {
		if !IsValidSpaceOrder(u.Order) || len(u.Order) == 0 || u.Order[len(u.Order)-1] == spaceOrderMin {
			return false
		}
		for i := range applied {
			if applied[i].RoomID == u.RoomID {
				applied[i].Order, applied[i].HasOrder = u.Order, true
			}
		}
	}
	return slices.IsSortedFunc(applied, func(a, b SpaceOrderItem) int {
		return compareSpaceOrder(a.Order, a.ordered(), a.RoomID, b.Order, b.ordered(), b.RoomID)
	})
}

// spreadSpaceOrders returns k increasing orders strictly between lo and hi,
// spaced by bisection so later moves keep room. An empty lo or hi is
// unbounded. It returns nil when they do not fit within 50 bytes.
func spreadSpaceOrders(lo, hi string, k int) []string {
	out := make([]string, k)
	if !spreadInto(out, lo, hi) {
		return nil
	}
	return out
}

func spreadInto(out []string, lo, hi string) bool {
	if len(out) == 0 {
		return true
	}
	m := len(out) / 2
	key, ok := spaceOrderBetween(lo, hi)
	if !ok {
		return false
	}
	out[m] = key
	return spreadInto(out[:m], lo, key) && spreadInto(out[m+1:], key, hi)
}

// spaceOrderBetween returns a valid order strictly between lo and hi that does
// not end in 0x20, so another order always fits after it. An empty lo or hi
// is unbounded. lo and hi may be any strings other clients wrote, including
// ones ending in 0x20, of unequal length or 50 bytes long.
//
// Unlike the base-95 averaging the MSC sketches, this never pads with 0x20,
// which would make " " and "  " collide although they sort apart.
func spaceOrderBetween(lo, hi string) (string, bool) {
	if hi != "" && lo >= hi {
		return "", false
	}
	return spaceOrderWalk(lo, hi, make([]byte, 0, spaceOrderMaxLen), true, hi != "")
}

// spaceOrderWalk extends buf one digit at a time. lowTight says buf still
// equals lo's prefix and upTight that it equals hi's, so the next digit is
// bounded by theirs.
func spaceOrderWalk(lo, hi string, buf []byte, lowTight, upTight bool) (string, bool) {
	for i := len(buf); i < spaceOrderMaxLen; i++ {
		var low, up int
		if lowTight && i < len(lo) {
			low = int(lo[i]) - spaceOrderMin
		} else {
			// buf equals all of lo, so any extension already sorts after it.
			lowTight = false
		}
		up = spaceOrderDigits - 1
		if upTight {
			if i >= len(hi) {
				return "", false
			}
			up = int(hi[i]) - spaceOrderMin
		}

		// End here with a digit strictly inside the bounds, never 0x20.
		first, last := max(low, 1), up
		if lowTight {
			first = max(low+1, 1)
		}
		if upTight {
			last = up - 1
		}
		if first <= last {
			return string(append(buf, byte(spaceOrderMin+(first+last+1)/2))), true
		}
		if low > up {
			return "", false
		}
		// buf is then a proper prefix of hi, so it sorts before hi as it is.
		if upTight && len(buf) > 0 && buf[len(buf)-1] != spaceOrderMin && string(buf) > lo {
			return string(buf), true
		}
		if lowTight && upTight && low < up {
			// hi's digit is one above lo's. Following lo needs room after lo's
			// tail, following hi room before hi's tail; take the shorter.
			a, okA := spaceOrderWalk(lo, hi, append(slices.Clone(buf), byte(spaceOrderMin+low)), true, false)
			b, okB := spaceOrderWalk(lo, hi, append(slices.Clone(buf), byte(spaceOrderMin+up)), false, true)
			switch {
			case okA && (!okB || len(a) <= len(b)):
				return a, true
			case okB:
				return b, true
			}
			return "", false
		}
		buf = append(buf, byte(spaceOrderMin+low))
		if upTight && low < up {
			upTight = false
		}
	}
	return "", false
}
