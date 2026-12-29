// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

func TestDragSelectArming(t *testing.T) {
	var drag DragSelectController[int]
	drag.LeavePressed(0)
	if _, ok := drag.ArmedAnchor(1); ok {
		t.Fatal("leave without a press armed a drag")
	}
	drag.Press(0)
	drag.LeavePressed(1)
	if _, ok := drag.ArmedAnchor(2); ok {
		t.Fatal("leaving a different row armed a drag")
	}
	drag.LeavePressed(0)
	if _, ok := drag.ArmedAnchor(0); ok {
		t.Fatal("re-entering the pressed row started a sweep")
	}
	if anchor, ok := drag.ArmedAnchor(2); !ok || anchor != 0 {
		t.Fatalf("armed anchor = %d, %v, want 0, true", anchor, ok)
	}
	drag.beginArmedDrag(nil)
	drag.Press(1)
	drag.LeavePressed(1)
	if _, ok := drag.ArmedAnchor(2); ok || !drag.Dragging() || drag.Anchor() != 0 {
		t.Fatal("another press replaced the active drag")
	}
	drag.EndDrag()
	drag.Press(1)
	drag.LeavePressed(1)
	drag.ClearPress()
	if _, ok := drag.ArmedAnchor(2); ok || drag.Dragging() {
		t.Fatal("cancelled press was still armed")
	}
}

func TestDragSelectPaintSweeps(t *testing.T) {
	rows := []int{0, 1, 2, 3, 4, 5}
	for _, test := range []struct {
		name string
		base map[int]bool
		want []map[int]bool
	}{
		{
			name: "paint on",
			base: map[int]bool{3: true, 5: true},
			want: []map[int]bool{
				{2: true, 3: true, 5: true},
				{2: true, 3: true, 4: true, 5: true},
				{2: true, 3: true, 5: true},
				{0: true, 1: true, 2: true, 3: true, 5: true},
			},
		},
		{
			name: "paint off through an empty selection",
			base: map[int]bool{2: true, 4: true},
			want: []map[int]bool{
				{4: true},
				{},
				{4: true},
				{4: true},
			},
		},
		{
			name: "paint off",
			base: map[int]bool{0: true, 2: true, 4: true, 5: true},
			want: []map[int]bool{
				{0: true, 4: true, 5: true},
				{0: true, 5: true},
				{0: true, 4: true, 5: true},
				{4: true, 5: true},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var drag DragSelectController[int]
			selected := maps.Clone(test.base)
			drag.BeginDrag(2, selected)
			for step, to := range []int{2, 4, 2, 0} {
				from := drag.Anchor()
				got := drag.Paint(rows[min(from, to) : max(from, to)+1])
				if !maps.Equal(got, test.want[step]) {
					t.Fatalf("sweep %d to %d = %v, want %v", from, to, got, test.want[step])
				}
			}
			if !maps.Equal(selected, test.base) {
				t.Fatalf("sweep mutated original selection: %v", selected)
			}
		})
	}
}

func TestDragSelectEdgeSpeed(t *testing.T) {
	for _, test := range []struct {
		y, height, scale, want core.Points
	}{
		{0, 0, 1, 0},
		{-100, 200, 1, -25},
		{-24, 200, 1, -25},
		{0, 200, 1, -18},
		{24, 200, 1, -11},
		{48, 200, 1, 0},
		{100, 200, 1, 0},
		{152, 200, 1, 0},
		{176, 200, 1, 11},
		{200, 200, 1, 18},
		{224, 200, 1, 25},
		{300, 200, 1, 25},
		{48, 400, 2, -22},
		{450, 400, 2, 50},
	} {
		if got := dragEdgeSpeed(test.y, test.height, test.scale); got != test.want {
			t.Errorf("speed at %v/%v scale %v = %v, want %v", test.y, test.height, test.scale, got, test.want)
		}
	}
}

type dragTestClock struct {
	t       *testing.T
	pending func()
}

func (clock *dragTestClock) after(delay time.Duration, tick func()) func() bool {
	clock.t.Helper()
	if clock.pending != nil || delay != 16*time.Millisecond {
		clock.t.Fatalf("scheduled tick with pending=%v, delay=%v", clock.pending != nil, delay)
	}
	clock.pending = tick
	return func() bool {
		active := clock.pending != nil
		clock.pending = nil
		return active
	}
}

func (clock *dragTestClock) advance() {
	clock.t.Helper()
	if clock.pending == nil {
		clock.t.Fatal("no edge tick scheduled")
	}
	tick := clock.pending
	clock.pending = nil
	tick()
}

func TestDragSelectTouchSweep(t *testing.T) {
	var drag DragSelectController[int]
	clock := dragTestClock{t: t}
	rows := []int{0, 1, 2, 3, 4, 5}
	var selected map[int]bool
	var lastY, lookupY core.Points
	offset := 0
	itemAt := func(pageY core.Points) (int, core.Points, core.Points, bool) {
		lookupY = pageY
		localY := pageY - 100
		return int(localY/50) + offset, localY, 200, true
	}
	paint := func(to int) {
		from := drag.Anchor()
		selected = drag.Paint(rows[min(from, to) : max(from, to)+1])
	}
	updateEdge := func(y, height core.Points, onTick func()) {
		drag.UpdateEdgeScroll(y, height, 1, clock.after, func(step core.Points) {
			if step <= 0 {
				t.Fatalf("bottom edge step = %v", step)
			}
			offset++
		}, onTick)
	}
	drag.TouchMove(280, &lastY, itemAt, paint, updateEdge)
	if selected != nil || clock.pending != nil {
		t.Fatal("touch move without a drag painted or scrolled")
	}
	drag.BeginDrag(1, nil)
	drag.TouchMove(280, &lastY, itemAt, paint, updateEdge)
	if !maps.Equal(selected, map[int]bool{1: true, 2: true, 3: true}) {
		t.Fatalf("initial touch sweep = %v", selected)
	}
	drag.TouchMove(295, &lastY, itemAt, paint, updateEdge)
	clock.advance()
	clock.advance()
	if lookupY != 295 || !maps.Equal(selected, map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true}) {
		t.Fatalf("after scrolling under finger at %v: %v", lookupY, selected)
	}
	drag.TouchMove(160, &lastY, itemAt, paint, updateEdge)
	if clock.pending != nil || !maps.Equal(selected, map[int]bool{1: true, 2: true, 3: true}) {
		t.Fatalf("returning to center: pending=%v, selection=%v", clock.pending != nil, selected)
	}
}

func TestDragSelectEndCancelsEdgeScroll(t *testing.T) {
	var drag DragSelectController[string]
	clock := dragTestClock{t: t}
	var moved core.Points
	nudge := func(step core.Points) { moved += step }
	drag.BeginDrag("first", nil)
	drag.UpdateEdgeScroll(0, 200, 1, clock.after, nudge, nil)
	drag.UpdateEdgeScroll(176, 200, 1, clock.after, nudge, nil)
	clock.advance()
	if moved != 11 || clock.pending == nil {
		t.Fatalf("speed change: moved=%v, pending=%v", moved, clock.pending != nil)
	}
	stale := clock.pending
	drag.EndDrag()
	if drag.Dragging() || clock.pending != nil {
		t.Fatal("EndDrag left the drag or timer active")
	}
	drag.BeginDrag("second", nil)
	drag.UpdateEdgeScroll(0, 200, 1, clock.after, nudge, drag.EndDrag)
	stale()
	if moved != 11 {
		t.Fatal("a cancelled tick scrolled a later drag")
	}
	clock.advance()
	if moved != -7 || drag.Dragging() || clock.pending != nil {
		t.Fatalf("end during tick: moved=%v, dragging=%v, pending=%v", moved, drag.Dragging(), clock.pending != nil)
	}
}
