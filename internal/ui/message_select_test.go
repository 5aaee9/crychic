// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestMultiMessageSelectionToolbarAndCopy(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!sel:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SelectRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       "First message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			MsgType:    "m.text",
			Body:       "Second message",
			Timestamp:  t0.Add(time.Minute),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m3",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			MsgType:    "m.text",
			Body:       "Third message",
			Timestamp:  t0.Add(2 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Composer is visible before selection mode.
	app.Find("id:chat-composer")

	// A synthetic mouse-leave alone (e.g. clicking an image that opens a modal)
	// must not activate multi-message selection unless the drag crosses into another row.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected mouse-leave alone not to activate selection")
	}
	a.handleMessageRowMouseEnter(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonNone})

	// Simulate left-drag starting on $m1, leaving $m1's row boundary, and entering $m2.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)

	if app.Exists("id:chat-composer") && app.Find("id:chat-composer").Frame.Size.Height != 0 {
		t.Fatal("expected chat composer hidden while selection toolbar is shown")
	}
	app.Find("id:message-selection-bar")
	app.Find("text:2 selected")
	app.Find("id:message-selection-bar >> label:Generate Image")
	app.Find("id:message-selection-bar >> label:Copy")
	if app.Exists("id:message-selection-bar >> label:Delete") {
		t.Fatal("expected Delete button hidden when non-deletable messages are selected")
	}

	// Drag-to-paint in selection mode: starting on unselected $m3 selects $m3 while keeping $m1/$m2.
	a.beginSelectionDrag(rid, "$m3")
	a.handleMessageRowMouseEnter(nil, rid, "$m3", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)
	app.Find("text:3 selected")

	// Drag-to-paint starting on a selected message's text (where OnPressDown is
	// consumed by text selection and only MouseDown/Leave/Enter fire) paints OFF.
	a.handleMessageRowMouseDown(rid, "$m3", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m3", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseUp(core.MouseButtonEvent{Button: core.MouseButtonLeft})
	app.Advance(0)
	if a.selectedMessageCount() != 1 || !a.isMessageSelected("$m1") {
		t.Fatalf("after drag-paint OFF from selected $m3 to $m2: selected=%d, $m1=%v; want 1, true", a.selectedMessageCount(), a.isMessageSelected("$m1"))
	}
	// Re-select $m2 and $m3 for the copy-conversation check below.
	a.toggleMessageSelection("$m2")
	a.toggleMessageSelection("$m3")
	app.Advance(0)
	app.Find("text:3 selected")

	// Right-click on selected message shows Copy Conversation, Generate Image, and Cancel.
	app.RightClick("text:First message")
	app.Advance(0)
	app.Find("role:menu >> label:Copy Conversation")
	app.Find("role:menu >> label:Generate Image")
	app.Find("role:menu >> label:Cancel Selection")
	app.Press("role:menu >> label:Copy Conversation")
	app.Advance(0)

	conv := app.Clipboard
	if !strings.Contains(conv, "Alice [") || !strings.Contains(conv, "]: First message\nBob [") || !strings.Contains(conv, "]: Third message") {
		t.Fatalf("unexpected conversation clipboard = %q", conv)
	}
	if a.hasSelectedMessages() {
		t.Fatal("expected selection cleared after copying conversation")
	}
	app.Find("id:chat-composer")

	// Selecting only own message ($m3) shows the Delete button in the toolbar.
	app.RightClick("text:Third message")
	app.Advance(0)
	app.Press("label:Select")
	app.Advance(0)
	app.Find("text:1 selected")
	app.Find("id:message-selection-bar >> label:Delete")

	// Close button (X) exits selection mode.
	app.Press("id:message-selection-header >> label:Cancel Selection")
	app.Advance(0)
	if a.hasSelectedMessages() {
		t.Fatal("expected Close button to exit selection mode")
	}
	app.Find("id:chat-composer")
}

func TestMessageDragSelectionRequiresClickDownOnMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!seldrag:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DragSelectRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			MsgType: "m.text", Body: "First message", Timestamp: t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m2", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob",
			MsgType: "m.text", Body: "Second message", Timestamp: t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Crossing rows with left button held WITHOUT a click-down on a message
	// (e.g. drag starting from a scrollbar, context menu, sidebar, or empty space)
	// must never trigger message selection.
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected drag without message click-down not to trigger message selection")
	}

	// Non-left click-down on a message must not arm drag selection.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonRight})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected right click-down not to trigger message selection")
	}

	// Left click-down on $m1, leaving $m1, entering $m2 selects both; dragging
	// back to $m1 before releasing keeps $m1 selected.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 2 {
		t.Fatalf("expected 2 selected messages during drag, got %d", a.selectedMessageCount())
	}
	a.handleMessageRowMouseEnter(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseUp(core.MouseButtonEvent{Button: core.MouseButtonLeft})
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 1 || !a.isMessageSelected("$m1") {
		t.Fatalf("expected only $m1 selected after dragging back, got count=%d", a.selectedMessageCount())
	}

	// Context menu Select and Cancel Selection still work cleanly.
	a.clearMessageSelection()
	app.RightClick("text:First message")
	app.Advance(0)
	app.Press("label:Select")
	app.Advance(0)
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 1 {
		t.Fatalf("expected 1 selected message after Select menu item, got %d", a.selectedMessageCount())
	}
	app.RightClick("text:First message")
	app.Advance(0)
	app.Press("role:menu >> label:Cancel Selection")
	app.Advance(0)
	if a.hasSelectedMessages() {
		t.Fatal("expected selection cleared")
	}
}

func TestBuildExportMessageGroups(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.Local)
	rid := id.RoomID("!exp:example.org")
	tl := []*state.Message{
		{EventID: "$1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "one", Timestamp: t0},
		{EventID: "$2", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "two", Timestamp: t0.Add(20 * time.Second)},
		{EventID: "$3", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "three", Timestamp: t0.Add(40 * time.Second)},
		{EventID: "$4", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "next day", Timestamp: t0.Add(24 * time.Hour)},
	}

	// Selecting only the 2nd message in a burst must restore its avatar & header (Compact: false).
	groups := buildExportMessageGroups(tl, map[id.EventID]bool{"$2": true})
	if len(groups) != 1 || !groups[0].HasAvatar || len(groups[0].Rows) != 1 || groups[0].Rows[0].Compact {
		t.Fatalf("expected 2nd-in-burst to render with avatar and non-compact header, got %+v", groups)
	}

	// Selecting $1 and $3 (skipping $2) must break grouping even though both are Alice within 2 min.
	groups = buildExportMessageGroups(tl, map[id.EventID]bool{"$1": true, "$3": true})
	if len(groups) != 2 || groups[0].Rows[0].Compact || groups[1].Rows[0].Compact || !groups[1].HasAvatar {
		t.Fatalf("expected gap between $1 and $3 to split into 2 groups with avatars, got %+v", groups)
	}

	// Selecting consecutive $1, $2 plus next-day $4: $1+$2 group together, $4 starts a new day with DateLabel.
	groups = buildExportMessageGroups(tl, map[id.EventID]bool{"$1": true, "$2": true, "$4": true})
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}
	if len(groups[0].Rows) != 2 || groups[0].Rows[0].Compact || !groups[0].Rows[1].Compact {
		t.Fatalf("expected $1 and $2 compacted into one group, got %+v", groups[0].Rows)
	}
	if groups[1].DateLabel == "" || !groups[1].HasAvatar || groups[1].Rows[0].Compact {
		t.Fatalf("expected next-day $4 to have DateLabel and avatar, got %+v", groups[1])
	}

	// A reply from the same sender within 2 minutes must NOT compact under the previous message.
	tlReply := []*state.Message{
		{EventID: "$r1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "first", Timestamp: t0},
		{EventID: "$r2", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "reply", Timestamp: t0.Add(30 * time.Second), ReplyTo: &state.ReplyRef{EventID: "$r1"}},
	}
	groups = buildExportMessageGroups(tlReply, map[id.EventID]bool{"$r1": true, "$r2": true})
	if len(groups) != 2 || !groups[1].HasAvatar || groups[1].Rows[0].Compact {
		t.Fatalf("expected reply message to start a new group with avatar, got %+v", groups)
	}
}

func TestProgrammaticScrollSuppressesLongClickSelection(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!progscrollsel:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ProgScrollSelect"}
		for i := 0; i < 40; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				MsgType:    "m.text",
				Body:       fmt.Sprintf("Message %d", i),
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
			})
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Settle()

	// 1. Long-clicking during an animated programmatic jump (e.g. reply jump)
	// must not select any messages.
	a.chatView.ScrollToIndexAt(20, 0.4, 0, true, false)
	if !a.chatView.IsProgrammaticScrolling() {
		t.Fatal("expected IsProgrammaticScrolling() true during animated jump")
	}
	a.handleMessageRowMouseDown(rid, "$m39", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m39", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m30", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatalf("expected no messages selected during animated jump, got %d", a.selectedMessageCount())
	}
	app.Settle()

	// 2. Holding left-click on a message when an instant programmatic jump runs
	// clears the pending press so rows crossing under the cursor are not selected.
	a.handleMessageRowMouseDown(rid, "$m20", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.chatView.ScrollToIndexAt(0, 0, 0, false, false)
	a.handleMessageRowMouseLeave(rid, "$m20", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatalf("expected no messages selected across programmatic jump, got %d", a.selectedMessageCount())
	}
	app.Settle()

	// 3. Normal drag-to-select with edge auto-scroll (NudgeScroll) still scrolls
	// and selects messages beyond the current view.
	a.handleMessageRowMouseDown(rid, "$m0", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m0", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if !a.selection.dragging() || a.selectedMessageCount() != 2 {
		t.Fatalf("expected drag selection active with 2 messages, active=%v count=%d", a.selection.dragging(), a.selectedMessageCount())
	}
	beforeY := a.chatView.scrollY
	if !a.chatView.NudgeScroll(80) {
		t.Fatal("expected NudgeScroll to scroll the timeline during drag selection")
	}
	if a.chatView.scrollY <= beforeY {
		t.Fatalf("expected scrollY to advance during NudgeScroll: before=%v after=%v", beforeY, a.chatView.scrollY)
	}
	if a.chatView.IsProgrammaticScrolling() {
		t.Fatal("expected NudgeScroll not to mark IsProgrammaticScrolling()")
	}
	a.handleMessageRowMouseEnter(nil, rid, "$m10", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseUp(core.MouseButtonEvent{Button: core.MouseButtonLeft})
	if a.selectedMessageCount() != 11 {
		t.Fatalf("expected 11 selected messages after edge-scroll drag, got %d", a.selectedMessageCount())
	}
}

// A press on a message in selection mode toggles it once: by the drag it
// starts as it goes down, or, while the timeline scrolls itself (a jump or a
// page key still moving it) and no drag can start, as it completes.
func TestMessageSelectionPressTogglesWhileTimelineScrollsItself(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!selscroll:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ScrollSelectRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			MsgType: "m.text", Body: "First message", Timestamp: t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m2", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob",
			MsgType: "m.text", Body: "Second message", Timestamp: t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	a.startMessageSelection(nil, "$m1")
	app.Advance(0)

	// press runs a press on the row's selection overlay: down, up, then the
	// completed press.
	press := func(evID id.EventID) {
		dragged := a.beginSelectionDrag(rid, evID)
		a.endSelectionDrag()
		if !dragged {
			a.toggleMessageSelection(evID)
		}
		app.Advance(0)
	}
	press("$m2")
	if a.selectedMessageCount() != 2 || !a.isMessageSelected("$m2") {
		t.Fatalf("after press: selected=%d, $m2=%v; want 2, true", a.selectedMessageCount(), a.isMessageSelected("$m2"))
	}

	a.chatView.ScrollToIndexAt(0, 0, 0, true, false)
	if !a.isProgrammaticTimelineScroll() {
		t.Fatal("expected the timeline to report a programmatic scroll")
	}
	if a.beginSelectionDrag(rid, "$m2") {
		t.Fatal("expected no drag to start while the timeline scrolls itself")
	}
	a.endSelectionDrag()
	// Re-arm animated scroll before each press since press advances the frame.
	a.chatView.ScrollToIndexAt(0, 0, 0, true, false)
	press("$m2")
	if a.selectedMessageCount() != 1 || a.isMessageSelected("$m2") {
		t.Fatalf("press while scrolling did not deselect $m2: selected=%d", a.selectedMessageCount())
	}
	a.chatView.ScrollToIndexAt(0, 0, 0, true, false)
	press("$m2")
	if a.selectedMessageCount() != 2 || !a.isMessageSelected("$m2") {
		t.Fatalf("press while scrolling did not select $m2: selected=%d", a.selectedMessageCount())
	}
}

func newSelectionBarTestApp(t *testing.T, scale int, fontScale float32) (*App, *nsgotest.App) {
	t.Helper()
	resetUIScale(t)
	const rid = id.RoomID("!selection:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Selection"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$img", RoomID: rid, Sender: s.Account.UserID, SenderName: "Alice",
			MsgType: "m.image", Body: "photo.png", MediaMXC: "mxc://example.org/photo",
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$text", RoomID: rid, Sender: s.Account.UserID, SenderName: "Alice",
			MsgType: "m.text", Body: "Second",
		})
	})
	prefs := config.DefaultPreferences()
	prefs.InterfaceScale = scale
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(320, 780), nsgotest.Environment(core.Environment{Locale: "en-US", FontScale: fontScale}))
	app.Advance(0)
	a.activePane.Set(paneChat)
	app.Settle()
	return a, app
}

func TestSelectionActionsFitChatPane(t *testing.T) {
	a, app := newSelectionBarTestApp(t, 100, 1)
	app.Find("label:Back to rooms")
	a.startMessageSelection(nil, "$img")
	app.Settle()
	app.Find("id:message-selection-header >> text:1 selected")
	if app.Exists("label:Back to rooms") || app.Exists("label:Room details") {
		t.Fatal("room header is still visible during selection")
	}
	for _, width := range []core.Points{320, 360, 390, 412, 440, 480, 720, 960} {
		app.Resize(width, 780)
		app.Settle()
		bar := app.Find("id:message-selection-bar").Bounds()
		right := bar.Origin.X + bar.Size.Width
		if right > width || (width == 720 && bar.Size.Width >= width) {
			t.Fatalf("width %v: unexpected chat pane bounds %+v", width, bar)
		}
		prev := bar.Origin.X
		for _, label := range []string{"Copy", "Forward", "Generate Image", "Delete"} {
			button := app.Find("id:message-selection-bar >> label:" + label).Bounds()
			if button.Origin.X < prev || button.Origin.X+button.Size.Width > right || button.Size.Width < uiPt(44) || button.Size.Height < uiPt(44) {
				t.Fatalf("width %v: %s bounds %+v, previous right %v, bar %+v", width, label, button, prev, bar)
			}
			prev = button.Origin.X + button.Size.Width
		}
	}
	a.toggleMessageSelection("$text")
	app.Settle()
	app.Find("id:message-selection-header >> text:2 selected")
	app.Press("id:message-selection-bar >> label:Copy")
	app.Settle()
	if a.hasSelectedMessages() || !strings.Contains(app.Clipboard, "Second") {
		t.Fatalf("copy did not finish selection: clipboard %q", app.Clipboard)
	}
	app.Find("label:Room details")
}

func TestSelectionOverflowAtLargeScale(t *testing.T) {
	a, app := newSelectionBarTestApp(t, 150, 1)
	a.startMessageSelection(nil, "$img")
	app.Settle()
	const more = "id:message-selection-more"
	bar := app.Find("id:message-selection-bar").Bounds()
	copyButton := app.Find("id:message-selection-bar >> label:Copy").Bounds()
	menu := app.Find(more).Bounds()
	if menu.Origin.X < copyButton.Origin.X+copyButton.Size.Width || menu.Origin.X+menu.Size.Width > bar.Origin.X+bar.Size.Width || menu.Size.Width < uiPt(44) {
		t.Fatalf("copy %+v and overflow %+v must fit inside %+v", copyButton, menu, bar)
	}
	app.Press(more)
	app.Settle()
	app.Find("role:menu >> label:Forward")
	app.Find("role:menu >> label:Generate Image")
	app.Find("role:menu >> label:Delete")
	app.Resize(480, 780)
	app.Settle()
	if app.Exists(more) || app.Exists("role:menu >> label:Delete") {
		t.Fatal("overflow remained open after the actions fit")
	}
	app.Find("id:message-selection-bar >> label:Delete")
	if got := app.Find("id:message-selection-bar").Bounds().Size.Height; got != bar.Size.Height {
		t.Fatalf("bar height changed from %v to %v when actions unfolded", bar.Size.Height, got)
	}
	app.Resize(320, 780)
	app.Settle()
	app.Press(more)
	app.Settle()
	app.Press("role:menu >> label:Delete")
	app.Settle()
	if !a.hasModal("delete-message") || !app.Exists("id:delete-preview") || a.hasSelectedMessages() {
		t.Fatal("overflow Delete did not open confirmation for the selected image")
	}
}

func TestSelectionDeleteProgressSurvivesOverflow(t *testing.T) {
	a, app := newSelectionBarTestApp(t, 150, 2)
	a.startMessageSelection(nil, "$img")
	a.toggleMessageSelection("$text")
	app.Settle()
	a.batchDelete.Set(batchDeleteProgress{done: 1, total: 2})
	app.Settle()
	progress := app.Find("id:message-selection-header >> id:message-selection-delete-progress").Bounds()
	bar := app.Find("id:message-selection-bar").Bounds()
	if progress.Origin.X+progress.Size.Width > bar.Origin.X+bar.Size.Width {
		t.Fatalf("delete progress %+v outside chat at double font size", progress)
	}
	app.Press("id:message-selection-more")
	app.Settle()
	app.Find("role:menu >> label:Generate Image")
	if app.Exists("role:menu >> label:Delete") {
		t.Fatal("Delete is still offered during batch deletion")
	}
}

func TestSelectionEscapeCancelsPendingLoadFirst(t *testing.T) {
	a, app, _, _, msgs := newJumpBackTestApp(t, 20, 500, 600, nil)
	a.activePane.Set(paneChat)
	a.toggleMessageSelection(msgs[5].EventID)
	app.Settle()
	cancelled := false
	a.registerPendingLoad(func() { cancelled = true })
	app.Key("escape")
	if !cancelled || !a.hasSelectedMessages() {
		t.Fatal("Escape should cancel the load and keep selection")
	}
	app.Key("escape")
	if a.hasSelectedMessages() {
		t.Fatal("second Escape should clear selection")
	}
}

func TestMessageSelectionIndicatorDoesNotShiftLayout(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!selbar:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SelectBarRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       strings.Repeat("word ", 33) + "end",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			MsgType:    "m.text",
			Body:       "Second message",
			Timestamp:  t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 640))
	app.Advance(0)

	if got := len(app.Query("id:message-selection-indicator")); got != 0 {
		t.Fatalf("selection indicator count before selection = %d, want 0", got)
	}
	bodiesBefore := app.Query("id:message-body")
	if len(bodiesBefore) != 2 {
		t.Fatalf("message-body count = %d, want 2", len(bodiesBefore))
	}
	b0Before := bodiesBefore[0].Bounds()
	b1Before := bodiesBefore[1].Bounds()
	scrollBounds := app.Find("id:chat-timeline-scroll").Bounds()

	a.startMessageSelection(nil, "$m1")
	app.Advance(0)

	indicators := app.Query("id:message-selection-indicator")
	if len(indicators) != 1 {
		t.Fatalf("selection indicator count = %d, want 1", len(indicators))
	}
	indBounds := indicators[0].Bounds()
	if indBounds.Size.Width != uiPt(4) {
		t.Fatalf("selection indicator width = %v, want %v", indBounds.Size.Width, uiPt(4))
	}
	box := chatRowBoxLayout(scrollBounds.Size.Width)
	pillLeft := uiPt(core.Points(4))
	if box.padL < uiPt(16) {
		pillLeft = uiPt(3)
	}
	if wantLeft := scrollBounds.Origin.X + box.marginL + pillLeft; indBounds.Origin.X != wantLeft {
		t.Fatalf("selection indicator left edge = %v, want %v", indBounds.Origin.X, wantLeft)
	}

	bodiesAfter := app.Query("id:message-body")
	b0After := bodiesAfter[0].Bounds()
	b1After := bodiesAfter[1].Bounds()
	if b0After.Origin.X != b0Before.Origin.X || b0After.Size.Width != b0Before.Size.Width || b0After.Size.Height != b0Before.Size.Height {
		t.Fatalf("selected message body shifted: before=%+v after=%+v", b0Before, b0After)
	}
	if b1After.Origin.X != b1Before.Origin.X || b1After.Size.Width != b1Before.Size.Width || b1After.Size.Height != b1Before.Size.Height {
		t.Fatalf("unselected message body shifted: before=%+v after=%+v", b1Before, b1After)
	}

	a.clearMessageSelection()
	app.Advance(0)
	if got := len(app.Query("id:message-selection-indicator")); got != 0 {
		t.Fatalf("selection indicator count after clear = %d, want 0", got)
	}
}

// The composer has no frame while the selection bar replaces it, so leaving
// selection fades it in where it lands instead of growing it from the corner.
func TestLeavingSelectionFadesComposerInPlace(t *testing.T) {
	const rid = id.RoomID("!lobby:example.org")
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 3)
	})
	a.selectRoom(rid)
	app.Settle()
	a.toggleMessageSelection("$m0")
	app.Settle()

	a.clearMessageSelection()
	app.Advance(16 * time.Millisecond)
	if card := app.Find("id:chat-composer").Children[0]; card.ShownFrame != card.Frame {
		t.Fatalf("composer card moved from %v to %v", card.ShownFrame, card.Frame)
	}
	if got := app.Animated("id:chat-composer-dock").Opacity; got >= 1 {
		t.Fatalf("composer opacity on its first frame = %v, want it fading in", got)
	}
	app.Advance(32 * time.Millisecond)
	if got := app.Animated("id:chat-composer-dock").Opacity; got <= 0 || got >= 1 {
		t.Fatalf("composer opacity mid fade = %v", got)
	}
	app.Advance(time.Second)
	if got := app.Animated("id:chat-composer-dock").Opacity; got != 1 {
		t.Fatalf("composer opacity after fade = %v, want 1", got)
	}
}

func TestSelectionHitUsesNearestVisibleMessage(t *testing.T) {
	view := new(chatView)
	rows := []chatRow{
		{Kind: chatRowMessage, Msg: &state.Message{EventID: "$a"}, AnchorEventID: "$anchor", ReadEventID: "$read"},
		{Kind: chatRowMessage, Msg: &state.Message{EventID: "$b"}},
		{Kind: chatRowDayDivider},
		{Kind: chatRowMessage, Msg: &state.Message{EventID: "$c"}},
		{Kind: chatRowUnreadDivider},
		{Kind: chatRowStatus, Msg: &state.Message{EventID: "$status"}},
		{Kind: chatRowMessage, Msg: &state.Message{EventID: "$d"}},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		view.modelSig = core.NewSignal(cx, &chatTimelineModel{Rows: rows})
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 150, Top: 40}},
			Children: []core.Node{core.List{
				TestID:        "selection-hit-list",
				Ref:           &view.ref,
				Alignment:     core.ListAlignEnd,
				Style:         core.Style{Width: core.Pt(100), Height: core.Pt(330)},
				Gap:           10,
				EstimatedSize: 20,
				Header:        core.View{Style: core.Style{Height: core.Pt(30)}},
				Footer:        core.View{Style: core.Style{Height: core.Pt(30)}},
				Count:         func() int { return view.modelSig.Get().Len() },
				Row: func(*core.Scope, core.ListRow) core.Node {
					return core.View{Style: core.Style{Height: core.Pt(20)}}
				},
			}},
		}
	}, nsgotest.Size(400, 450))
	bounds, ok := view.ref.Bounds()
	if !ok || bounds.Origin.Y == 0 {
		t.Fatalf("missing offset list: %+v", bounds)
	}
	start := func(index int) core.Points {
		t.Helper()
		y, height, ok := view.ref.ListItemRange(index)
		if !ok || height != 20 {
			t.Fatalf("row %d: start=%v height=%v ok=%v", index, y, height, ok)
		}
		return y
	}
	check := func(name string, y core.Points, want id.EventID) {
		t.Helper()
		got, localY, height, ok := view.EventIDAtPageY(bounds.Origin.Y + y)
		if !ok || got != want || localY != y || height != bounds.Size.Height {
			t.Errorf("%s: got (%q, %v, %v, %v), want (%q, %v, %v, true)", name, got, localY, height, ok, want, y, bounds.Size.Height)
		}
	}
	check("above", -30, "$a")
	check("leading room", 1, "$a")
	check("header", start(0)-20, "$a")
	check("message ID", start(0)+10, "$a")
	check("gap near previous", start(0)+21, "$a")
	check("gap near next", start(1)-1, "$b")
	check("day divider near previous", start(2)+1, "$b")
	check("day divider near next", start(2)+19, "$c")
	check("unread divider", start(4)+10, "$c")
	check("status", start(5)+10, "$d")
	check("footer", start(6)+40, "$d")
	check("below", bounds.Size.Height+30, "$d")

	view.modelSig.Set(&chatTimelineModel{Rows: []chatRow{
		{Kind: chatRowMessage}, {Kind: chatRowMessage, Msg: &state.Message{}}, rows[5],
	}})
	app.Advance(0)
	check("no selectable row", start(1)+10, "")
	view.modelSig.Set(nil)
	app.Advance(0)
	check("empty list still updates edge", -20, "")
}

func TestOutsideSelectionDragRechecksRecycledRows(t *testing.T) {
	view := new(chatView)
	rows := make([]chatRow, 100)
	for i := range rows {
		rows[i] = chatRow{Kind: chatRowMessage, Msg: &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i))}}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		view.modelSig = core.NewSignal(cx, &chatTimelineModel{Rows: rows})
		return core.List{
			TestID:        "timeline",
			Ref:           &view.ref,
			Style:         core.Style{Width: core.Pt(200), Height: core.Pt(100)},
			EstimatedSize: 20,
			Count:         func() int { return view.modelSig.Get().Len() },
			Row: func(*core.Scope, core.ListRow) core.Node {
				return core.View{Style: core.Style{Height: core.Pt(20)}}
			},
		}
	}, nsgotest.Size(200, 100))
	var drag DragSelectController[id.EventID]
	drag.BeginDrag("$m0", nil)
	var lastY core.Points
	var target id.EventID
	var tick func()
	drag.TouchMove(125, &lastY, view.EventIDAtPageY, func(key id.EventID) { target = key }, func(y, height core.Points, onTick func()) {
		if dragEdgeSpeed(y, height, 1) <= dragEdgeSpeed(height, height, 1) {
			t.Errorf("drag beyond viewport did not accelerate: y=%v height=%v", y, height)
		}
		tick = onTick
	})
	if target != "$m4" || tick == nil {
		t.Fatalf("below viewport: target=%q edge tick=%v", target, tick != nil)
	}
	app.ScrollTo("id:timeline", core.Point{Y: 1009})
	tick()
	if target != "$m55" {
		t.Fatalf("stationary finger after scroll selected %q, want last partially visible row $m55", target)
	}
	if got, localY, _, ok := view.EventIDAtPageY(-25); !ok || got != "$m50" || localY != -25 {
		t.Fatalf("above scrolled viewport: target=%q localY=%v ok=%v", got, localY, ok)
	}
	if got, _, _, _ := view.EventIDAtPageY(35); got != "$m52" {
		t.Fatalf("recycled row selected %q, want $m52", got)
	}
}

func TestTouchHoldDragSelectsAndEdgeScrolls(t *testing.T) {
	rid := id.RoomID("!touchdrag:example.org")
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msgs := make([]*state.Message, 40)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$td%d", i)),
			RoomID:     rid,
			Sender:     id.UserID(fmt.Sprintf("@u%d:example.org", i%4)),
			SenderName: fmt.Sprintf("User %d", i%4),
			MsgType:    "m.text",
			Body:       fmt.Sprintf("Touch drag message %d", i),
			Timestamp:  t0.Add(time.Duration(i) * time.Minute),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "TouchDrag"}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 780), nsgotest.Environment(core.Environment{
		Locale: "en-US",
		OS:     core.OSAndroid,
	}))
	app.Advance(0)
	if a.isSinglePane() {
		a.activePane.Set(paneChat)
		app.Advance(0)
	}
	app.Settle()

	scrollBox := app.Find("id:chat-timeline-scroll").Bounds()
	startLocal := core.Point{X: scrollBox.Size.Width / 2, Y: scrollBox.Size.Height - 60}

	// 1. Direct touch drag without holding must NOT enter selection mode.
	f := app.Touch("id:chat-timeline-scroll", startLocal)
	f.Move(core.Point{X: startLocal.X, Y: startLocal.Y - 80})
	app.Advance(400 * time.Millisecond)
	f.Lift()
	if a.hasSelectedMessagesUntracked() {
		t.Fatal("direct touch drag without holding must not enter selection mode")
	}

	// 2. Long-press (350ms) enters selection mode and dragging upward without
	// releasing paints selection across crossed rows and auto-scrolls at top edge.
	f = app.Touch("id:chat-timeline-scroll", startLocal)
	app.Advance(400 * time.Millisecond)
	if !a.hasSelectedMessagesUntracked() || a.selectedMessageCount() != 1 {
		t.Fatalf("expected long-press to select 1 message, active=%v count=%d", a.hasSelectedMessagesUntracked(), a.selectedMessageCount())
	}

	// Drag upward to near the top edge of the timeline.
	scrollYBefore, _, _ := a.chatView.Metrics()
	f.Move(core.Point{X: startLocal.X, Y: 10})
	countAfterDrag := a.selectedMessageCount()
	if countAfterDrag <= 1 {
		t.Fatalf("expected upward drag after long-press to select multiple messages, got %d", countAfterDrag)
	}

	// Hold near the top edge: edge auto-scroll should move up and extend selection.
	app.Advance(200 * time.Millisecond)
	scrollYAfter, _, _ := a.chatView.Metrics()
	if scrollYAfter >= scrollYBefore {
		t.Fatalf("expected top-edge auto-scroll to decrease scrollY: before=%v after=%v", scrollYBefore, scrollYAfter)
	}
	if a.selectedMessageCount() <= countAfterDrag {
		t.Fatalf("expected edge auto-scroll to select additional messages: before=%d after=%d", countAfterDrag, a.selectedMessageCount())
	}

	f.Lift()
	if a.selection.dragging() {
		t.Fatal("expected lifting finger to end touch selection drag")
	}

	// 3. Already in selection mode, direct drag without holding still does not
	// start drag-painting.
	countAfterRelease := a.selectedMessageCount()
	f = app.Touch("id:chat-timeline-scroll", startLocal)
	f.Move(core.Point{X: startLocal.X, Y: startLocal.Y - 120})
	f.Lift()
	if a.selectedMessageCount() != countAfterRelease {
		t.Fatalf("direct drag in selection mode changed selection count: %d -> %d", countAfterRelease, a.selectedMessageCount())
	}

	// 4. Long-press on selectable text of an already-selected message must be
	// left for free text selection rather than deselecting the message.
	bodies := app.Query("id:message-body")
	if len(bodies) == 0 {
		t.Fatal("expected mounted message-body views")
	}
	var selectedBodyBounds core.Bounds
	foundSelectedBody := false
	for _, b := range bodies {
		bb := b.Bounds()
		if evID, _, _, ok := a.chatView.EventIDAtPageY(bb.Origin.Y + bb.Size.Height/2); ok && a.isMessageSelected(evID) {
			selectedBodyBounds = bb
			foundSelectedBody = true
			break
		}
	}
	if !foundSelectedBody {
		t.Fatal("expected at least one selected message body on screen")
	}
	bodyLocal := core.Point{
		X: selectedBodyBounds.Origin.X - scrollBox.Origin.X + selectedBodyBounds.Size.Width/2,
		Y: selectedBodyBounds.Origin.Y - scrollBox.Origin.Y + selectedBodyBounds.Size.Height/2,
	}
	f = app.Touch("id:chat-timeline-scroll", bodyLocal)
	app.Advance(400 * time.Millisecond)
	if a.selection.dragging() {
		t.Fatal("long-press on selectable text of a selected message must not start drag deselection")
	}
	if a.selectedMessageCount() != countAfterRelease {
		t.Fatalf("long-press on selectable text deselected message: %d -> %d", countAfterRelease, a.selectedMessageCount())
	}
	f.Lift()
}

// iOS selects the word under a finger by itself, after a longer hold than the
// one that selects the message.
func TestTouchHoldLeavesTextUnselected(t *testing.T) {
	rid := id.RoomID("!holdtext:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "HoldText"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$held",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			MsgType:       "m.text",
			Body:          "Tea at four",
			FormattedBody: "Tea at <b>four</b>",
			Timestamp:     time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC),
		})
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640), nsgotest.Environment(core.Environment{
		Locale: "en-US", OS: core.OSLinux,
	}))
	app.Settle()

	const body, bar = "id:message-body", "id:message-text-selection-bar"
	text := core.Bounds{Size: app.Find(body).Bounds().Size}
	f := app.Touch(body, core.Point{X: 4, Y: 4})
	app.Advance(500 * time.Millisecond)
	if !a.isMessageSelected("$held") {
		t.Fatal("holding a finger on the message did not select it")
	}
	app.SelectText(body, text)
	if app.Exists(bar) {
		t.Fatal("the hold that selected the message also selected its text")
	}
	f.Lift()
	app.SelectText(body, text)
	if !app.Exists(bar) {
		t.Fatal("the text of a selected message cannot be selected")
	}
}
