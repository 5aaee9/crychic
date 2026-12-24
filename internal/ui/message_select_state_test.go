// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"
)

func newSelectionScrollApp(t *testing.T) (a *App, app *nsgotest.App, rid id.RoomID, start, next id.EventID) {
	t.Helper()
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	return a, app, rid, msgs[len(msgs)/2].EventID, msgs[len(msgs)/2+1].EventID
}

func dragSelect(a *App, rid id.RoomID, from, to id.EventID) {
	a.handleMessageRowMouseDown(rid, from, core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, from, core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, to, core.MouseEvent{PressedButton: core.MouseButtonLeft})
}

func TestSelectionEndStopsEdgeScroll(t *testing.T) {
	for name, end := range map[string]func(*App){
		"clear":    (*App).clearMessageSelection,
		"drag end": (*App).endSelectionDrag,
	} {
		t.Run(name, func(t *testing.T) {
			a, app, rid, start, next := newSelectionScrollApp(t)
			dragSelect(a, rid, start, next)
			app.Settle()
			_, _, viewportH := a.chatView.Metrics()
			before := a.chatView.scrollY
			a.updateSelectionEdgeScroll(a.chatRootScope(), 0, viewportH, core.MouseButtonLeft)
			app.Advance(50 * time.Millisecond)
			if a.chatView.scrollY >= before {
				t.Fatalf("dragging at the top edge did not scroll up from %v, now %v", before, a.chatView.scrollY)
			}
			end(a)
			app.Advance(0)
			stopped := a.chatView.scrollY
			app.Advance(200 * time.Millisecond)
			if a.chatView.scrollY != stopped {
				t.Fatalf("scrolled from %v to %v after the drag ended", stopped, a.chatView.scrollY)
			}
		})
	}
}

func TestClearedSelectionIgnoresOldScrollTicks(t *testing.T) {
	a, _, rid, start, next := newSelectionScrollApp(t)
	dragSelect(a, rid, start, next)
	old, started := a.selection.scrollAt(-10)
	if !started {
		t.Fatal("the first edge move did not start scrolling")
	}
	if step, ok := a.selection.scrollStep(old); !ok || step != -10 {
		t.Fatalf("step = %v, %v, want -10", step, ok)
	}
	if gen, started := a.selection.scrollAt(-12); started || gen != old {
		t.Fatal("a speed change started a second run of ticks")
	}

	a.clearMessageSelection()
	if _, ok := a.selection.scrollStep(old); ok {
		t.Fatal("a tick scrolls after the selection was cleared")
	}

	// A new drag scrolls at its own pace while the old tick is still due.
	dragSelect(a, rid, start, next)
	gen, started := a.selection.scrollAt(6)
	if !started {
		t.Fatal("the new drag did not start scrolling")
	}
	if _, ok := a.selection.scrollStep(old); ok {
		t.Fatal("the tick of the cleared drag scrolls the new one")
	}
	if step, ok := a.selection.scrollStep(gen); !ok || step != 6 {
		t.Fatalf("new step = %v, %v, want 6", step, ok)
	}
}
