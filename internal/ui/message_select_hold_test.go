// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// rowScreenY is how far below the viewport's top edge the row showing evID
// starts.
func rowScreenY(t *testing.T, a *App, evID id.EventID) core.Points {
	t.Helper()
	v := a.chatView
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, r := range v.model.Rows {
		if r.Msg != nil && r.Msg.EventID == evID {
			return v.layout.OffsetAt(i) - v.scrollY
		}
	}
	t.Fatalf("row %s is not in the window", evID)
	return 0
}

// newSelectionHoldApp opens a room whose every other message wraps once the
// selection checkbox narrows the rows, and picks a row near the middle of the
// screen to start a selection on.
func newSelectionHoldApp(t *testing.T, scrolledUp, draft bool) (a *App, app *nsgotest.App, rid id.RoomID, start, next id.EventID) {
	t.Helper()
	long := func(s *state.Store, rid id.RoomID, msgs []*state.Message) {
		for i, m := range msgs {
			if i%2 == 0 {
				m.Body = strings.Repeat("word ", 33) + "end"
			}
		}
	}
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, long)
	if draft {
		app.Type("text:Message General", "one\ntwo\nthree\nfour")
		app.Settle()
	}
	if scrolledUp {
		_, contentH, vpH := a.chatView.Metrics()
		app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
		app.Advance(0)
		if a.chatView.IsFollowingBottom() {
			t.Fatal("expected free scrolling above the bottom")
		}
	} else if !a.chatView.IsFollowingBottom() {
		t.Fatal("expected to rest at the bottom")
	}
	_, _, vpH := a.chatView.Metrics()
	for i := len(msgs) - 2; i > 0; i-- {
		if y := rowScreenY(t, a, msgs[i].EventID); y > vpH/4 && y < vpH*2/3 {
			return a, app, rid, msgs[i].EventID, msgs[i+1].EventID
		}
	}
	t.Fatal("no row near the middle of the screen")
	return
}

func dragSelect(a *App, rid id.RoomID, from, to id.EventID) {
	a.handleMessageRowMouseDown(rid, from, core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, from, core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, to, core.MouseEvent{PressedButton: core.MouseButtonLeft})
}

func TestSelectionStartRowStaysInPlace(t *testing.T) {
	for _, tc := range []struct {
		name              string
		scrolledUp, draft bool
	}{
		{"at bottom", false, false},
		{"scrolled up", true, false},
		{"scrolled up with a tall draft", true, true},
	} {
		t.Run(tc.name+" by drag", func(t *testing.T) {
			a, app, rid, start, next := newSelectionHoldApp(t, tc.scrolledUp, tc.draft)
			y0 := rowScreenY(t, a, start)
			dragSelect(a, rid, start, next)
			app.Settle()
			if a.selectedMessageCount() != 2 {
				t.Fatalf("selected %d messages, want 2", a.selectedMessageCount())
			}
			if y := rowScreenY(t, a, start); y != y0 {
				t.Fatalf("start row moved from %v to %v", y0, y)
			}
		})
		t.Run(tc.name+" from the menu", func(t *testing.T) {
			a, app, _, start, _ := newSelectionHoldApp(t, tc.scrolledUp, tc.draft)
			y0 := rowScreenY(t, a, start)
			a.startMessageSelection(nil, start)
			app.Settle()
			if y := rowScreenY(t, a, start); y != y0 {
				t.Fatalf("start row moved from %v to %v", y0, y)
			}
		})
	}
}

func TestSelectionEndReturnsToFollowingBottom(t *testing.T) {
	a, app, rid, start, next := newSelectionHoldApp(t, false, false)
	dragSelect(a, rid, start, next)
	a.endSelectionDrag()
	app.Settle()
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected the start row to hold while selecting")
	}
	a.clearMessageSelection()
	app.Settle()
	if !a.chatView.IsFollowingBottom() || chatBottomGap(a) != 0 {
		t.Fatalf("expected to follow the bottom again, gap %v", chatBottomGap(a))
	}
}

func TestSelectionEndKeepsScrolledPosition(t *testing.T) {
	a, app, rid, start, next := newSelectionHoldApp(t, true, false)
	dragSelect(a, rid, start, next)
	a.endSelectionDrag()
	app.Settle()
	a.clearMessageSelection()
	app.Settle()
	if a.chatView.HasPin() || a.chatView.IsFollowingBottom() {
		t.Fatal("expected free reading after the selection ends")
	}
}
