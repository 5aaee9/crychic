// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

func newJumpBackTestApp(t *testing.T, count int, width, height core.Points, customize func(s *state.Store, rid id.RoomID, msgs []*state.Message)) (*App, *nsgotest.App, *state.Store, id.RoomID, []*state.Message) {
	t.Helper()
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!jumpback:example.org")
	st := state.NewStore()
	var msgs []*state.Message
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
		for i := 0; i < count; i++ {
			m := &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$jb%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "A",
				Body:       fmt.Sprintf("Message number %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			}
			msgs = append(msgs, m)
			s.UpsertMessageLocked(rid, m)
		}
		if count > 0 {
			last := msgs[count-1]
			s.ReadPositions[rid] = state.ReadPosition{
				EventID:   last.EventID,
				Timestamp: last.Timestamp,
			}
		}
		if customize != nil {
			customize(s, rid, msgs)
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(width, height), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}
	return a, app, st, rid, msgs
}

func TestJumpBackSingleReplyAndHighlight(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, func(s *state.Store, rid id.RoomID, msgs []*state.Message) {
		b := msgs[78]
		b.Sender = "@bob:example.org"
		b.SenderName = "Bob"
		b.SenderAbbr = "B"
		b.Body = "Replying to message 10"
		b.ReplyTo = &state.ReplyRef{
			EventID:    msgs[10].EventID,
			SenderName: "Alice",
			Snippet:    msgs[10].Body,
			Resolved:   true,
		}
	})

	if a.chatView.CanJumpBack() {
		t.Fatal("expected empty jump-back stack initially")
	}

	// Jump from B ($jb78) to A ($jb10).
	a.jumpToMessageFrom(rid, msgs[10].EventID, msgs[78].EventID)
	app.Advance(0)

	if got := a.highlightedEvent.Get(); got != msgs[10].EventID {
		t.Fatalf("highlighted after forward jump = %q, want %q", got, msgs[10].EventID)
	}
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back stack to be active after far jump")
	}
	backPill := app.Find("id:chat-jump-back-pill")
	if backPill.Frame.Size.Width <= 0 {
		t.Fatalf("expected chat-jump-back-pill visible, got frame %+v", backPill.Frame)
	}
	if got := app.Find("text:Go to bottom"); got.Frame.Size.Width <= 0 {
		t.Fatalf("expected Go to bottom pill side by side with Back pill, got %+v", got.Frame)
	}

	top := a.chatView.JumpBackTop()
	enTip := formatJumpBackTooltip(locales.In("en"), top)
	if !strings.Contains(enTip, "Bob: Replying to message 10") {
		t.Fatalf("en tooltip = %q, want sender + reply snippet", enTip)
	}
	zhTip := formatJumpBackTooltip(locales.In("zh-Hans"), top)
	if !strings.Contains(zhTip, "返回 Bob：Replying to message 10") {
		t.Fatalf("zh tooltip = %q, want localized sender + reply snippet", zhTip)
	}

	// Click the Back pill to return to B ($jb78).
	app.Press("id:chat-jump-back-pill")
	app.Advance(motionPopover + 20*time.Millisecond)

	if got := a.highlightedEvent.Get(); got != msgs[78].EventID {
		t.Fatalf("highlighted after jump back = %q, want %q", got, msgs[78].EventID)
	}
	if a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back stack empty after returning (no re-push)")
	}
	if got := app.Query("id:chat-jump-back-pill"); len(got) != 0 {
		t.Fatalf("expected Back pill hidden after returning, got %d", len(got))
	}
}

func TestJumpBackMultiHopChainAndCyclePrevention(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 100, 900, 600, nil)

	// Chain: C ($jb95) -> B ($jb50) -> A ($jb5).
	a.jumpToMessageFrom(rid, msgs[50].EventID, msgs[95].EventID)
	app.Advance(0)
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[50].EventID)
	app.Advance(0)

	if top := a.chatView.JumpBackTop(); !top.Active || top.EventID != msgs[50].EventID {
		t.Fatalf("top after chain = %+v, want %q", top, msgs[50].EventID)
	}

	// Back #1 -> B ($jb50), leaving C ($jb95) on stack.
	if !a.chatView.JumpBack() {
		t.Fatal("expected first JumpBack to succeed")
	}
	app.Advance(0)
	if got := a.highlightedEvent.Get(); got != msgs[50].EventID {
		t.Fatalf("highlighted after first back = %q, want %q", got, msgs[50].EventID)
	}
	if top := a.chatView.JumpBackTop(); !top.Active || top.EventID != msgs[95].EventID {
		t.Fatalf("top after first back = %+v, want %q", top, msgs[95].EventID)
	}

	// Back #2 -> C ($jb95), emptying stack.
	if !a.chatView.JumpBack() {
		t.Fatal("expected second JumpBack to succeed")
	}
	app.Advance(0)
	if got := a.highlightedEvent.Get(); got != msgs[95].EventID {
		t.Fatalf("highlighted after second back = %q, want %q", got, msgs[95].EventID)
	}
	if a.chatView.CanJumpBack() {
		t.Fatal("expected stack empty after popping full chain")
	}

	// Cycle prevention: C -> B -> A, then jumping directly from A back to B pops B instead of pushing A.
	a.jumpToMessageFrom(rid, msgs[50].EventID, msgs[95].EventID)
	app.Advance(0)
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[50].EventID)
	app.Advance(0)
	a.jumpToMessageFrom(rid, msgs[50].EventID, msgs[5].EventID)
	app.Advance(0)

	if top := a.chatView.JumpBackTop(); !top.Active || top.EventID != msgs[95].EventID {
		t.Fatalf("top after cycle jump A->B = %+v, want %q", top, msgs[95].EventID)
	}
	a.jumpToMessageFrom(rid, msgs[95].EventID, msgs[50].EventID)
	app.Advance(0)
	if a.chatView.CanJumpBack() {
		t.Fatal("expected jumping to root origin C to clear stack without cycles")
	}
}

func TestJumpBackAcrossFocusedTimelinesAndFailureDoesNotPush(t *testing.T) {
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	a, app, st, rid, liveMsgs := newJumpBackTestApp(t, 40, 900, 600, nil)

	makeBatch := func(prefix string, startIdx, n int) []*state.Message {
		out := make([]*state.Message, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$%s%d", prefix, startIdx+i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "A",
				Body:       fmt.Sprintf("Old %s %d", prefix, startIdx+i),
				Timestamp:  t0.Add(-time.Duration(1000-startIdx-i) * time.Minute),
			})
		}
		return out
	}

	var sessionSeq atomic.Uint64
	a.chatView.focusMessageFn = func(_ context.Context, roomID id.RoomID, target id.EventID) (id.EventID, error) {
		switch target {
		case "$deleted":
			return "", mxerr.ErrHiddenDeletedMessage
		case "$oldA5":
			st.WithLock(func(s *state.Store) {
				s.FocusedTimelines[roomID] = &state.FocusedTimeline{
					Session:       sessionSeq.Add(1),
					TargetEventID: target,
					Messages:      makeBatch("oldA", 0, 20),
					Rev:           1,
				}
			})
			return target, nil
		case "$oldB3":
			st.WithLock(func(s *state.Store) {
				s.FocusedTimelines[roomID] = &state.FocusedTimeline{
					Session:       sessionSeq.Add(1),
					TargetEventID: target,
					Messages:      makeBatch("oldB", 0, 20),
					Rev:           1,
				}
			})
			return target, nil
		default:
			return "", fmt.Errorf("unknown target %s", target)
		}
	}

	// Failed async jump (404) must not push onto jump-back stack.
	a.jumpToMessageFrom(rid, "$missing", liveMsgs[35].EventID)
	waitUntil(t, app, "toast for missing message", func() bool {
		return a.toastText.Get() != ""
	})
	if a.chatView.CanJumpBack() {
		t.Fatal("failed jump must not push onto jump-back stack")
	}

	// Live ($jb35) -> Focused #1 ($oldA5).
	a.jumpToMessageFrom(rid, "$oldA5", liveMsgs[35].EventID)
	waitUntil(t, app, "focused #1 landing", func() bool {
		return a.chatView.IsFocused() && a.chatView.CanJumpBack()
	})
	if top := a.chatView.JumpBackTop(); top.EventID != liveMsgs[35].EventID {
		t.Fatalf("stack top after live->focused1 = %q, want %q", top.EventID, liveMsgs[35].EventID)
	}
	if got := app.Find("text:Jump to latest messages"); got.Frame.Size.Width <= 0 {
		t.Fatalf("expected Jump to latest pill beside Back pill in focused mode, got %+v", got.Frame)
	}

	a.jumpToMessageFrom(rid, "$deleted", "$oldA5")
	waitUntil(t, app, "toast for deleted message", func() bool {
		return a.toastText.Get() == locales.In("en").MsgDeletedGeneric()
	})
	if !a.chatView.IsFocused() || a.chatView.JumpBackTop().EventID != liveMsgs[35].EventID {
		t.Fatal("hidden target changed the current history or jump-back stack")
	}

	// Focused #1 ($oldA5) -> Focused #2 ($oldB3).
	a.jumpToMessageFrom(rid, "$oldB3", "$oldA5")
	waitUntil(t, app, "focused #2 landing", func() bool {
		return a.chatView.JumpBackTop().EventID == "$oldA5"
	})

	// Back #1 reloads Focused #1 ($oldA5).
	if !a.chatView.JumpBack() {
		t.Fatal("expected first JumpBack across focused timelines to succeed")
	}
	waitUntil(t, app, "return to focused #1", func() bool {
		return a.highlightedEvent.Get() == "$oldA5"
	})
	if top := a.chatView.JumpBackTop(); !top.Active || top.EventID != liveMsgs[35].EventID {
		t.Fatalf("stack top after first focused back = %+v, want %q", top, liveMsgs[35].EventID)
	}

	// Back #2 exits focused timeline and returns to live ($jb35).
	if !a.chatView.JumpBack() {
		t.Fatal("expected second JumpBack to live timeline to succeed")
	}
	app.Advance(0)
	if a.chatView.IsFocused() {
		t.Fatal("expected focused mode cleared after returning to live message")
	}
	if got := a.highlightedEvent.Get(); got != liveMsgs[35].EventID {
		t.Fatalf("highlighted after return to live = %q, want %q", got, liveMsgs[35].EventID)
	}
	if a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back stack empty after returning to live")
	}
}

func TestJumpBackSameScreenSuppressesPill(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, func(s *state.Store, rid id.RoomID, msgs []*state.Message) {
		msgs[5].IsRedacted = true
		msgs[77].IsRedacted = true
		s.Threads[rid] = map[id.EventID]state.ThreadSummary{msgs[77].EventID: {Count: 1}}
	})
	a.setShowDeletedMessages(false)
	app.Advance(0)

	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[79].EventID)
	app.Advance(0)
	if a.toastText.Get() != locales.In("en").MsgDeletedGeneric() || a.highlightedEvent.Get() != "" || a.chatView.CanJumpBack() {
		t.Fatal("jump to a hidden message should only show the deleted message toast")
	}

	// A deleted thread root with replies remains visible in the viewport.
	a.jumpToMessageFrom(rid, msgs[77].EventID, msgs[79].EventID)
	app.Advance(0)

	if got := a.highlightedEvent.Get(); got != msgs[77].EventID {
		t.Fatalf("expected nearby target to still highlight, got %q", got)
	}
	if a.chatView.CanJumpBack() {
		t.Fatal("expected same-screen jump not to push onto jump-back stack")
	}
	if got := app.Query("id:chat-jump-back-pill"); len(got) != 0 {
		t.Fatalf("expected Back pill hidden for same-screen jump, got %d", len(got))
	}
}

func TestJumpBackPrunesOnManualScrollAndClearsOnBottomOrRoomSwitch(t *testing.T) {
	a, app, st, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, func(s *state.Store, rid id.RoomID, _ []*state.Message) {
		other := id.RoomID("!other:example.org")
		s.Rooms[other] = &state.Room{ID: other, Name: "Other", HistoryStart: state.HistoryReached}
	})

	// Jump from $jb75 to $jb5.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected stack active after jump")
	}

	// Small manual scroll near $jb5 keeps the stack intact.
	curY, _, _ := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: curY + 40})
	app.Advance(0)
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected small context scroll around target to preserve jump-back stack")
	}

	// Manually scrolling back so $jb75 is visible auto-prunes $jb75.
	a.chatView.mu.Lock()
	idx75 := a.chatView.model.IndexByEventID(msgs[75].EventID)
	a.chatView.mu.Unlock()
	a.chatView.ScrollToIndexAt(idx75, 0.4, 0, false, false)
	app.Advance(0)
	if a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back top pruned once manually scrolled back into view")
	}

	// Clicking Go to bottom clears the stack.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected stack active before clicking Go to bottom")
	}
	app.Press("text:Go to bottom")
	app.Advance(0)
	if a.chatView.CanJumpBack() {
		t.Fatal("expected Go to bottom to clear jump-back stack")
	}

	// Switching rooms clears the stack.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected stack active before room switch")
	}
	_ = st
	a.selectRoom("!other:example.org")
	app.Advance(0)
	if a.chatView.CanJumpBack() {
		t.Fatal("expected switching room to clear jump-back stack")
	}
}

func TestJumpBackViewportAnchorAndBottomPreservation(t *testing.T) {
	a, app, st, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, nil)

	// Scroll to middle ($jb45 + 10pt) and jump without explicit fromEventID (pinned/date/search path).
	a.chatView.mu.Lock()
	idx45 := a.chatView.model.IndexByEventID(msgs[45].EventID)
	a.chatView.mu.Unlock()
	a.chatView.ScrollToIndexAt(idx45, 0, -10, false, false)
	app.Advance(0)

	a.chatView.JumpToMessage(rid, msgs[5].EventID)
	app.Advance(0)
	top := a.chatView.JumpBackTop()
	if !top.Active || top.Kind != chatJumpBackViewport || top.EventID != msgs[45].EventID {
		t.Fatalf("expected viewport anchor at %q, got %+v", msgs[45].EventID, top)
	}
	if tip := formatJumpBackTooltip(locales.In("en"), top); tip != "Return to previous position" {
		t.Fatalf("viewport jump-back tooltip = %q, want generic return label", tip)
	}

	a.chatView.mu.Lock()
	savedOff := a.chatView.jumpBack[len(a.chatView.jumpBack)-1].TopOffset
	a.chatView.mu.Unlock()
	a.highlightedEvent.Set("")
	if !a.chatView.JumpBack() {
		t.Fatal("expected viewport JumpBack to succeed")
	}
	app.Advance(0)
	// Rows above $jb45 measure while the view is away, so the saved offset,
	// not the one first requested, is where the view returns.
	_, gotEvID, gotOff, ok := a.chatView.TopPosition()
	if !ok || gotEvID != msgs[45].EventID || math.Abs(float64(gotOff-savedOff)) > 1 {
		t.Fatalf("restored TopPosition = (%q, %.1f, %v), want (%q, %.1f, true)", gotEvID, gotOff, ok, msgs[45].EventID, savedOff)
	}
	if got := a.highlightedEvent.Get(); got != "" {
		t.Fatalf("viewport JumpBack should not highlight message, got %q", got)
	}

	// Starting at live bottom ($jb79), jump to $jb5, receive 5 new messages, then return.
	app.Press("text:Go to bottom")
	app.Advance(0)
	a.chatView.JumpToMessage(rid, msgs[5].EventID)
	app.Advance(0)
	if top := a.chatView.JumpBackTop(); !top.Active || top.Kind != chatJumpBackBottom || top.EventID != msgs[79].EventID {
		t.Fatalf("expected bottom anchor at %q, got %+v", msgs[79].EventID, top)
	}

	lastTS := msgs[79].Timestamp
	st.WithLock(func(s *state.Store) {
		for i := 0; i < 5; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$jbnew%d", i)),
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				SenderAbbr: "B",
				Body:       fmt.Sprintf("New arrival %d", i),
				Timestamp:  lastTS.Add(time.Duration(i+1) * time.Minute),
			})
		}
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	if !a.chatView.JumpBack() {
		t.Fatal("expected bottom-origin JumpBack to succeed")
	}
	app.Advance(0)
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected returning to prior bottom anchor not to auto-follow past newly arrived messages")
	}
	var unread int
	st.WithRLock(func(s *state.Store) {
		unread, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if unread != 5 {
		t.Fatalf("expected 5 newly arrived messages to stay unread, got %d", unread)
	}
}

func TestJumpBackKeyboardMouseAndEscapePriority(t *testing.T) {
	// Compact width so threadPageOpen() and header back button are both exercised.
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 500, 600, nil)

	// 1. Alt+Left triggers JumpBack.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	app.Key("alt+left")
	app.Advance(0)
	if a.chatView.CanJumpBack() || a.highlightedEvent.Get() != msgs[75].EventID {
		t.Fatalf("expected Alt+Left to pop jump-back to %q, canJumpBack=%v highlighted=%q", msgs[75].EventID, a.chatView.CanJumpBack(), a.highlightedEvent.Get())
	}

	// 2. The mouse's back button over a message triggers JumpBack.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(chatJumpSlideMaxDuration)
	app.MouseDown("text:Message number 5", core.MouseButtonBack)
	app.MouseUp("id:chat-timeline-scroll", core.MouseButtonBack)
	app.Advance(0)
	if a.chatView.CanJumpBack() || a.highlightedEvent.Get() != msgs[75].EventID {
		t.Fatalf("expected MouseButtonBack to return to %q, canJumpBack=%v highlighted=%q", msgs[75].EventID, a.chatView.CanJumpBack(), a.highlightedEvent.Get())
	}

	// 3. Escape priority: narrow thread -> jump-back stack -> leave room.
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	a.openThread(rid, msgs[5].EventID)
	app.Advance(0)
	if !a.threadPageOpen() {
		t.Fatal("expected narrow-screen thread page open")
	}

	app.Back()
	app.Advance(0)
	if a.threadPageOpen() {
		t.Fatal("first Back/Escape should close narrow thread")
	}
	if !a.chatView.CanJumpBack() || a.selectedRoom.Get() != rid {
		t.Fatal("closing thread should preserve jump-back stack and stay in room")
	}

	app.Back()
	app.Advance(0)
	if a.chatView.CanJumpBack() {
		t.Fatal("second Back/Escape should pop jump-back stack")
	}
	if a.selectedRoom.Get() != rid {
		t.Fatal("popping jump-back stack should stay in room")
	}

	app.Back()
	app.Advance(0)
	if a.selectedRoom.Get() != "" {
		t.Fatalf("third Back/Escape should leave room, still in %q", a.selectedRoom.Get())
	}

	// 4. Compact header "Back to rooms" button leaves room directly even with jump-back stack active.
	a.selectRoom(rid)
	app.Advance(0)
	app.Advance(0)
	a.jumpToMessageFrom(rid, msgs[5].EventID, msgs[75].EventID)
	app.Advance(0)
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back stack active before clicking header back button")
	}
	app.Press("label:Back to rooms")
	app.Advance(0)
	if a.selectedRoom.Get() != "" {
		t.Fatalf("header Back to rooms button should leave room directly, still in %q", a.selectedRoom.Get())
	}
}

func TestJumpBackFromOlderToBottomShowsBackPillAlone(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 80, 900, 600, nil)

	// Scroll up to $jb10 first.
	a.chatView.mu.Lock()
	idx10 := a.chatView.model.IndexByEventID(msgs[10].EventID)
	a.chatView.mu.Unlock()
	a.chatView.ScrollToIndexAt(idx10, 0, 0, false, false)
	app.Advance(0)

	// Jump down to latest message ($jb79).
	a.jumpToMessageFrom(rid, msgs[79].EventID, msgs[10].EventID)
	app.Advance(motionPopover + 20*time.Millisecond)

	if a.chatView.IsAwayFromBottom() {
		t.Fatal("expected jumping to latest message not to show Go to bottom pill")
	}
	if !a.chatView.CanJumpBack() {
		t.Fatal("expected jump-back stack active after jumping from old message to bottom")
	}
	if got := app.Find("id:chat-jump-back-pill"); got.Frame.Size.Width <= 0 {
		t.Fatalf("expected Back pill visible alone at bottom, got %+v", got.Frame)
	}
	if got := app.Query("text:Go to bottom"); len(got) != 0 {
		t.Fatalf("expected Go to bottom pill hidden at bottom, got %d", len(got))
	}
}
