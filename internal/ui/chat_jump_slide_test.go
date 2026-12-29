// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestChatJumpSlideDuration(t *testing.T) {
	if got := chatJumpSlideDuration(600, 600); got != 400*time.Millisecond {
		t.Fatalf("1 viewport duration = %v, want 400ms", got)
	}
	if got := chatJumpSlideDuration(100, 600); got != chatJumpSlideMinDuration {
		t.Fatalf("short duration = %v, want min %v", got, chatJumpSlideMinDuration)
	}
	if got := chatJumpSlideDuration(6000, 600); got != chatJumpSlideMaxDuration {
		t.Fatalf("huge duration = %v, want max %v", got, chatJumpSlideMaxDuration)
	}
}

func TestChatJumpSlideFarScrollToEnd(t *testing.T) {
	roomID := id.RoomID("!slide:example.org")
	msgs := make([]*state.Message, 80)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:     roomID,
			Sender:     id.UserID(fmt.Sprintf("@u%d:example.org", i%3)),
			SenderName: fmt.Sprintf("User %d", i%3),
			Body:       fmt.Sprintf("Message %d", i),
			Timestamp:  base.Add(time.Duration(i) * time.Minute),
		}
	}

	m := buildChatTimelineModel(chatTimelineSource{RoomID: roomID, Raw: msgs})
	cv := newChatView(nil)
	var bindCx *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		bindCx = cx
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
		return core.View{Style: core.Style{Width: core.Pt(600), Height: core.Pt(400)}}
	}, nsgotest.Size(600, 400))
	_ = app

	cv.installModel(m, false)
	cv.mu.Lock()
	cv.restored = true
	cv.mu.Unlock()

	_, contentH, vpH := cv.Metrics()
	// Scroll to the very top (> 2 viewports away from bottom).
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})

	cv.ScrollToEnd(true, true)
	if got := cv.Mode(); got != chatModeFollowBottom {
		t.Fatalf("mode during far ScrollToEnd = %v, want follow bottom", got)
	}
	if !cv.jumpSlide.active() {
		t.Fatalf("expected far ScrollToEnd to activate ghost jump slide")
	}
	snap := cv.jumpSlide.ghostSig.GetUntracked()
	if len(snap.Groups) == 0 || snap.ViewportH != vpH {
		t.Fatalf("ghost snapshot = %+v, want non-empty groups and ViewportH=%v", snap, vpH)
	}

	// User drag immediately cancels the slide.
	cv.OnDragStart(roomID)
	if cv.jumpSlide.active() {
		t.Fatalf("expected OnDragStart to cancel active jump slide")
	}

	// Far jump runs to completion and clears the ghost overlay automatically.
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToEnd(true, true)
	if !cv.jumpSlide.active() {
		t.Fatalf("expected second far ScrollToEnd to activate ghost jump slide")
	}
	// A non-echo bottom scroll report (e.g. clamped after bottom rows measure
	// differently from estimates) must not cancel the active slide.
	maxY := contentH - vpH
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: maxY + 12},
		ContentSize: core.Size{Width: 600, Height: contentH + 12},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if !cv.jumpSlide.active() {
		t.Fatalf("expected bottom-clamped OnScroll not to cancel active jump slide")
	}
	app.Advance(0)
	app.Advance(chatJumpSlideMaxDuration)
	if cv.jumpSlide.active() {
		t.Fatalf("expected ghost jump slide to clear after animation completes")
	}

	// Short jump (<= 2 viewports) uses native ScrollTo animation, not ghost slide.
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: maxY - vpH},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToEnd(true, true)
	if cv.jumpSlide.active() {
		t.Fatalf("expected short ScrollToEnd not to activate ghost jump slide")
	}

	// Upward far ScrollToIndexAt (from bottom to row 0) slides up (Dir == -1).
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: maxY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToIndexAt(0, 0.4, 0, true, false)
	if !cv.jumpSlide.active() {
		t.Fatalf("expected far upward ScrollToIndexAt to activate ghost jump slide")
	}
	if got := cv.jumpSlide.ghostSig.GetUntracked().Dir; got != -1 {
		t.Fatalf("upward ScrollToIndexAt dir = %d, want -1", got)
	}
	app.Advance(0)
	app.Advance(chatJumpSlideMaxDuration)
	if cv.jumpSlide.active() {
		t.Fatalf("expected upward ghost jump slide to clear after completion")
	}

	// Downward far ScrollToIndexAt (from top to last row) slides down (Dir == +1).
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToIndexAt(m.Len()-1, 0.4, 0, true, false)
	if !cv.jumpSlide.active() {
		t.Fatalf("expected far downward ScrollToIndexAt to activate ghost jump slide")
	}
	if got := cv.jumpSlide.ghostSig.GetUntracked().Dir; got != 1 {
		t.Fatalf("downward ScrollToIndexAt dir = %d, want 1", got)
	}
	cv.cancelJumpSlide()

	// Cross-model timestamp direction: older target -> -1, newer target -> +1.
	cv.OnScroll(bindCx, core.ScrollEvent{
		Offset:      core.Point{Y: maxY / 2},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.mu.Lock()
	olderDir := cv.jumpDirectionToRowLocked(chatRow{Msg: &state.Message{Timestamp: base.Add(-time.Hour)}})
	newerDir := cv.jumpDirectionToRowLocked(chatRow{Msg: &state.Message{Timestamp: base.Add(24 * time.Hour)}})
	cv.mu.Unlock()
	if olderDir != -1 || newerDir != 1 {
		t.Fatalf("jumpDirectionToRowLocked = (older=%d, newer=%d), want (-1, 1)", olderDir, newerDir)
	}
}

// TestChatJumpSlideGoToBottomPillDisposingScope verifies that clicking the
// "Go to bottom" pill (whose core.Show scope disposes immediately as the pill
// hides) still runs the cross-slide animation to completion and unmounts the
// ghost overlay without freezing the timeline.
func TestChatJumpSlideGoToBottomPillDisposingScope(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 600, 600, nil)
	a.activePane.Set(paneChat)
	app.Advance(0)
	// Scroll to the very top (> 2 viewports above bottom) so the Go-to-bottom pill shows.
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	if len(app.Query("id:chat-new-messages-pill")) == 0 {
		t.Fatal("expected Go to bottom pill to be visible when scrolled to top")
	}

	app.Press("id:chat-new-messages-pill")
	app.Advance(motionPopover + 20*time.Millisecond)
	if len(app.Query("id:chat-new-messages-pill")) != 0 {
		t.Fatal("expected Go to bottom pill to hide after press")
	}
	if a.chatView.jumpSlide.seq == 0 {
		t.Fatal("expected far Go to bottom press to start ghost jump slide")
	}

	app.Advance(chatJumpSlideMaxDuration)
	if a.chatView.jumpSlide.active() || len(app.Query("id:chat-jump-ghost-overlay")) != 0 {
		t.Fatal("expected ghost jump slide to finish and unmount even after pill scope disposed")
	}
	if !a.chatView.IsFollowingBottom() {
		t.Fatal("expected timeline to be following bottom after Go to bottom completes")
	}
}

// TestChatJumpSlideFocusedContextLoad verifies that jumping to an earlier
// message outside the live window (e.g. an older pinned message loaded via
// /context) triggers an upward ghost cross-slide even when SyncFromStore
// installs the focused timeline before focusFn's callback runs.
func TestChatJumpSlideFocusedContextLoad(t *testing.T) {
	olderTS := time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC)
	var a *App
	var st *state.Store
	var rid id.RoomID
	done := make(chan struct{})
	focusFn := func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error) {
		defer close(done)
		st.WithLock(func(s *state.Store) {
			focused := make([]*state.Message, 25)
			for i := range focused {
				evID := id.EventID(fmt.Sprintf("$old%d", i))
				if i == 10 {
					evID = target
				}
				focused[i] = &state.Message{
					EventID:    evID,
					RoomID:     roomID,
					Sender:     "@alice:example.org",
					SenderName: "Alice",
					SenderAbbr: "A",
					Body:       fmt.Sprintf("Older pinned context %d", i),
					Timestamp:  olderTS.Add(time.Duration(i) * time.Minute),
				}
			}
			s.FocusedTimelines[roomID] = &state.FocusedTimeline{
				Session:       1,
				TargetEventID: target,
				Messages:      focused,
			}
			s.TimelineRev[roomID]++
		})
		a.rootCx.Post(func() {
			a.rev.Update(func(n uint64) uint64 { return n + 1 })
		})
		return target, nil
	}

	var app *nsgotest.App
	a, app, st, rid, _ = newJumpBackTestApp(t, 80, 600, 600, nil)
	a.chatView.focusMessageFn = focusFn
	beforeSeq := a.chatView.jumpSlide.seq

	a.chatView.JumpToMessage(rid, "$pinned-old")
	<-done
	app.Advance(0)
	if a.chatView.jumpSlide.seq == beforeSeq {
		t.Fatal("expected /context focused jump to trigger ghost jump slide")
	}
	if !a.chatView.jumpSlide.active() {
		t.Fatal("expected /context ghost jump slide to remain active until animation completes (not cancelled by focusFn follow-up)")
	}
	if got := a.chatView.jumpSlide.ghostSig.GetUntracked().Dir; got != -1 {
		t.Fatalf("earlier pinned /context jump dir = %d, want -1 (upward)", got)
	}

	// A follow-up store update for the same focused session (e.g. LoadingOlder
	// or reply metadata arriving) must NOT cancel the in-flight slide.
	st.WithLock(func(s *state.Store) {
		if ft := s.FocusedTimelines[rid]; ft != nil {
			ft.LoadingOlder = true
			s.TimelineRev[rid]++
		}
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	if !a.chatView.jumpSlide.active() {
		t.Fatal("same-session focused store update must not cancel active jump slide")
	}

	app.Advance(chatJumpSlideMaxDuration)
	if a.chatView.jumpSlide.active() {
		t.Fatal("expected /context ghost jump slide to finish and clear")
	}
}
