// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// chatBottomGap is how far the viewport's bottom edge sits above the end of
// the timeline.
func chatBottomGap(a *App) core.Points {
	y, contentH, vpH := a.chatView.Metrics()
	return contentH - vpH - y
}

func TestComposerCompactWidthSurvivesReflow(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 8, 900, 600, nil)
	field := app.Find(composerEditorSel)
	compact := field.Bounds().Size
	font := core.Font{Family: a.effectiveChatFontFamily(), Size: uiPt(14)}
	advance := core.Points(a.rootCx.MeasureText("M", font).Width)
	text := strings.Repeat("M", int((compact.Width-uiPt(8))/advance)+1)
	app.Type(composerEditorSel, text)
	app.Settle()
	checkLayout := func(wantStacked bool) {
		t.Helper()
		input := app.Find(composerEditorSel)
		if focused := composerInputFocused(app); input.ID != field.ID || !focused {
			t.Fatalf("input ID %v (was %v), focused=%v", input.ID, field.ID, focused)
		}
		box := input.Bounds()
		emoji := app.Find("id:composer-emoji-button").Bounds()
		stacked := box.Origin.Y+box.Size.Height <= emoji.Origin.Y
		if stacked != wantStacked {
			t.Fatalf("want stacked=%v, input %+v, emoji %+v", wantStacked, box, emoji)
		}
	}
	for range 4 {
		app.Advance(time.Second / 60)
		checkLayout(true)
		if size := field.Bounds().Size; size.Width <= compact.Width || size.Height != compact.Height {
			t.Fatalf("expected one full-width line, got %v from %v", size, compact)
		}
	}
	app.Key("shift+left")
	app.Key("shift+left")
	selection := a.composer.editor.Session().State().Selection
	if selection.To()-selection.From() != 2 {
		t.Fatal("expected two selected characters before reflow")
	}
	app.LayoutAnimation = nil
	app.Resize(960, 600)
	app.Settle()
	if app.LayoutAnimation != nil {
		t.Fatal("window resize animated the composer reflow")
	}
	checkLayout(false)
	if got := a.composer.editor.Session().State().Selection; !got.Eq(selection) {
		t.Fatalf("selection after resize %d..%d", got.From(), got.To())
	}
	app.Compose(composerEditorTextbox, "拼")
	a.setChatTextScale(125)
	app.Settle()
	checkLayout(true)
	a.setChatTextScale(100)
	app.Settle()
	checkLayout(false)
	if got := app.Find(composerEditorTextbox).Composing; got != "拼" {
		t.Fatalf("composition after scaling %q", got)
	}
	app.Compose(composerEditorTextbox, "")
}

func TestComposerNewlineAndReset(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 8, 900, 600, nil)
	spy := &sendKeySpy{calls: make(chan sendKeyCall, 1)}
	a.composerSendHook = spy
	const draft = "one\ntwo"
	compact := app.Find(composerEditorSel).Bounds().Size
	for _, action := range []string{"clear", "send", "cancel"} {
		if action == "cancel" {
			a.composer.editing.Set(&state.EditRef{EventID: "$edit", OrigBody: draft})
		}
		app.Type(composerEditorSel, "one")
		app.Key("shift+enter")
		app.Type(composerEditorSel, "two")
		app.Settle()
		if got := app.Find(composerEditorSel).Bounds().Size; got.Width <= compact.Width || got.Height != uiPt(52) {
			t.Fatalf("%s: multiline size %v, compact %v", action, got, compact)
		}
		switch action {
		case "clear":
			app.Key("mod+a")
			app.Key("backspace")
		case "send":
			app.Press("label:Send message")
			if got := spy.next(t).text; got != draft {
				t.Fatalf("sent %q", got)
			}
		case "cancel":
			app.Key("escape")
		}
		app.Settle()
		if got := app.Find(composerEditorSel).Bounds().Size; got != compact {
			t.Fatalf("%s: size %v, want %v", action, got, compact)
		}
	}
}

func TestComposerRichDraftAndCompositionStacking(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 8, 900, 600, nil)
	isStacked := func() bool {
		box := app.Find(composerEditorSel).Bounds()
		emoji := app.Find("id:composer-emoji-button").Bounds()
		return box.Origin.Y+box.Size.Height <= emoji.Origin.Y
	}

	// A short rich link whose raw Markdown URL is much longer than the compact
	// row stays single-row in rich mode, stacks in Markdown mode, and collapses
	// back when returning to rich mode.
	longLink := "[hi](https://example.com/" + strings.Repeat("a", 160) + ")"
	a.composer.setText(longLink)
	app.Settle()
	if isStacked() {
		t.Fatal("short rich link with long URL stacked prematurely")
	}
	a.setComposerMarkdownMode(true)
	app.Settle()
	if !isStacked() {
		t.Fatal("long raw Markdown link did not stack in Markdown mode")
	}
	a.setComposerMarkdownMode(false)
	app.Settle()
	if isStacked() {
		t.Fatal("returning to rich mode did not collapse short link back to compact row")
	}

	// Structured block nodes (e.g. blockquote) stack even with short text.
	a.composer.setText("> short")
	app.Settle()
	if !isStacked() {
		t.Fatal("blockquote draft did not stack")
	}

	// Clearing returns to compact single-row layout.
	a.composer.setText("")
	app.Settle()
	if isStacked() {
		t.Fatal("cleared draft remained stacked")
	}

	// A long IME composition preedit overflows the compact row, stacks, and
	// collapses again once cleared.
	app.Focus(composerEditorSel)
	app.Compose(composerEditorTextbox, strings.Repeat("拼", 80))
	app.Settle()
	if !isStacked() {
		t.Fatal("long IME composition did not stack")
	}
	app.Compose(composerEditorTextbox, "")
	app.Settle()
	if isStacked() {
		t.Fatal("clearing IME composition did not restore compact row")
	}
}

func newComposerMotionTestApp(t *testing.T, env core.Environment, extraRooms ...id.RoomID) (*App, *nsgotest.App, id.RoomID) {
	t.Helper()
	rid := id.RoomID("!composer-motion:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
		for i, extra := range extraRooms {
			s.Rooms[extra] = &state.Room{ID: extra, Name: fmt.Sprintf("Room %d", i+2), HistoryStart: state.HistoryReached}
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Environment(env), nsgotest.ManualFrames())
	app.Advance(time.Second)
	return a, app, rid
}

func shownWindowY(v *nsgotest.View) core.Points {
	y := v.ShownFrame.Origin.Y
	for p := v.Parent; p != nil; p = p.Parent {
		y += p.ShownFrame.Origin.Y - p.Offset.Y
	}
	return y
}

func TestComposerStackTransitionAnimatesExpandAndCollapse(t *testing.T) {
	a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"})
	card := func() *nsgotest.View { return app.Find("id:chat-composer").Children[0] }
	input := func() *nsgotest.View { return app.Find(composerEditorSel) }
	emoji := func() *nsgotest.View { return app.Find("id:composer-emoji-button") }

	compactCardH := card().Frame.Size.Height
	compactInputW := input().Frame.Size.Width
	compactEmojiY := shownWindowY(emoji())

	// Expanding from compact to stacked animates both card height and input width
	// while keeping the bottom-row controls anchored vertically in window space.
	font := core.Font{Family: a.effectiveChatFontFamily(), Size: uiPt(14)}
	advance := core.Points(a.rootCx.MeasureText("M", font).Width)
	oneLineOverflow := strings.Repeat("M", int((compactInputW-uiPt(8))/advance)+1)
	a.composer.setText(oneLineOverflow)
	app.Advance(0)
	stackedCardH := card().Frame.Size.Height
	stackedInputW := input().Frame.Size.Width
	if stackedCardH <= compactCardH || stackedInputW <= compactInputW {
		t.Fatalf("composer did not stack: cardH %v->%v, inputW %v->%v", compactCardH, stackedCardH, compactInputW, stackedInputW)
	}
	app.Advance(50 * time.Millisecond)
	midCardH := card().ShownFrame.Size.Height
	midInputW := input().ShownFrame.Size.Width
	if midCardH <= compactCardH || midCardH >= stackedCardH {
		t.Fatalf("expand skipped intermediate card height: start=%v mid=%v target=%v", compactCardH, midCardH, stackedCardH)
	}
	if midInputW <= compactInputW || midInputW >= stackedInputW {
		t.Fatalf("expand skipped intermediate input width: start=%v mid=%v target=%v", compactInputW, midInputW, stackedInputW)
	}
	if dy := math.Abs(float64(shownWindowY(emoji()) - compactEmojiY)); dy > 0.5 {
		t.Fatalf("emoji button drifted vertically during expand: %v -> %v", compactEmojiY, shownWindowY(emoji()))
	}

	// Reversing mid-flight smoothly retargets from the in-flight frame instead of snapping.
	a.composer.setText("")
	app.Advance(0)
	if got := card().ShownFrame.Size.Height; got <= compactCardH {
		t.Fatalf("mid-flight reversal snapped immediately: got %v, compact %v", got, compactCardH)
	}
	app.Advance(40 * time.Millisecond)
	if got := card().ShownFrame.Size.Height; got < compactCardH || got >= midCardH {
		t.Fatalf("mid-flight collapse did not move smoothly toward compact: got %v (mid=%v, compact=%v)", got, midCardH, compactCardH)
	}
	app.Advance(time.Second)
	if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height != compactCardH {
		t.Fatalf("collapse did not settle at compact height: shown=%v frame=%v compact=%v", c.ShownFrame, c.Frame, compactCardH)
	}

	// Pressing Shift+Enter flips stacked on commit 1 and grows input height via
	// OnContentSizeChange on the follow-up commit; the spring must retarget instead of snapping.
	app.Type(composerEditorSel, "one")
	app.Advance(time.Second)
	app.Key("shift+enter")
	app.Advance(30 * time.Millisecond)
	twoLineTargetH := card().Frame.Size.Height
	if twoLineTargetH <= stackedCardH {
		t.Fatalf("expected 2-line stacked height > 1-line stacked height: %v vs %v", twoLineTargetH, stackedCardH)
	}
	if got := card().ShownFrame.Size.Height; got <= compactCardH || got >= twoLineTargetH {
		t.Fatalf("Shift+Enter follow-up height update snapped spring: shown=%v compact=%v target=%v", got, compactCardH, twoLineTargetH)
	}
	app.Advance(time.Second)
	if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height != twoLineTargetH {
		t.Fatalf("Shift+Enter did not settle: shown=%v frame=%v", c.ShownFrame, c.Frame)
	}

	// Adding another line while already stacked uses the same transition.
	app.LayoutAnimation = nil
	app.Type(composerEditorSel, "two")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "three")
	app.Advance(30 * time.Millisecond)
	threeLineTargetH := card().Frame.Size.Height
	if threeLineTargetH <= twoLineTargetH {
		t.Fatalf("expected 3-line height > 2-line height: %v vs %v", threeLineTargetH, twoLineTargetH)
	}
	if got := card().ShownFrame.Size.Height; got <= twoLineTargetH || got >= threeLineTargetH {
		t.Fatalf("2->3 line growth skipped intermediate height: shown=%v twoLine=%v threeLine=%v", got, twoLineTargetH, threeLineTargetH)
	}
	app.Advance(time.Second)
	if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height != threeLineTargetH {
		t.Fatalf("3-line growth did not settle: shown=%v frame=%v", c.ShownFrame, c.Frame)
	}

	// Clearing a multi-line draft animates smoothly back to compact.
	a.composer.setText("")
	app.Advance(50 * time.Millisecond)
	if got := card().ShownFrame.Size.Height; got <= compactCardH || got >= threeLineTargetH {
		t.Fatalf("collapse from multiline skipped intermediate height: shown=%v compact=%v start=%v", got, compactCardH, threeLineTargetH)
	}
	app.Advance(time.Second)
	if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height != compactCardH {
		t.Fatalf("multiline collapse did not settle: shown=%v frame=%v", c.ShownFrame, c.Frame)
	}

	// Non-text composer height changes (such as opening and closing the reply
	// banner) also use the same spring while keeping the bottom controls anchored.
	app.LayoutAnimation = nil
	a.composer.replyTo.Set(&state.ReplyRef{EventID: "$r1", Sender: "@alice:example.org", SenderName: "Alice", Snippet: "hello"})
	app.Advance(40 * time.Millisecond)
	replyCardH := card().Frame.Size.Height
	if replyCardH <= compactCardH {
		t.Fatalf("reply banner did not grow composer card: %v -> %v", compactCardH, replyCardH)
	}
	if got := card().ShownFrame.Size.Height; got <= compactCardH || got >= replyCardH {
		t.Fatalf("reply banner open skipped intermediate height: shown=%v compact=%v target=%v", got, compactCardH, replyCardH)
	}
	if dy := math.Abs(float64(shownWindowY(emoji()) - compactEmojiY)); dy > 0.5 {
		t.Fatalf("emoji button drifted vertically during reply banner open: %v -> %v", compactEmojiY, shownWindowY(emoji()))
	}
	app.Advance(time.Second)
	a.composer.replyTo.Set(nil)
	app.Advance(40 * time.Millisecond)
	if got := card().ShownFrame.Size.Height; got <= compactCardH || got >= replyCardH {
		t.Fatalf("reply banner close skipped intermediate height: shown=%v compact=%v start=%v", got, compactCardH, replyCardH)
	}
	app.Advance(time.Second)
	if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height != compactCardH {
		t.Fatalf("reply banner close did not settle: shown=%v frame=%v", c.ShownFrame, c.Frame)
	}
}

func TestComposerMotionYieldsToScrolling(t *testing.T) {
	a, app, room := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"})
	a.chatView.OnDragStart(room)
	a.chatView.OnMomentumStart()
	a.chatView.OnDragEnd(room, core.ScrollEvent{})
	app.Advance(0)
	app.LayoutAnimation = nil
	a.composer.replyTo.Set(&state.ReplyRef{EventID: "$reply", Sender: "@alice:example.org", Snippet: "hello"})
	app.Advance(40 * time.Millisecond)
	card := app.Find("id:chat-composer").Children[0]
	if app.LayoutAnimation != nil || card.ShownFrame != card.Frame {
		t.Fatal("reply banner animated during momentum")
	}
	a.chatView.OnMomentumEnd()
	app.Advance(0)
	if app.LayoutAnimation != nil {
		t.Fatal("release replayed a skipped layout animation")
	}
	a.composer.replyTo.Set(nil)
	app.Advance(40 * time.Millisecond)
	if card := app.Find("id:chat-composer").Children[0]; card.ShownFrame == card.Frame {
		t.Fatal("reply banner did not animate after momentum ended")
	}
}

func TestComposerStackTransitionSkipsRoomSwitchAndReduceMotion(t *testing.T) {
	t.Run("room switch", func(t *testing.T) {
		r2 := id.RoomID("!composer-motion-2:example.org")
		a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US"}, r2)
		card := func() *nsgotest.View { return app.Find("id:chat-composer").Children[0] }
		compactCardH := card().Frame.Size.Height

		a.saveComposerDraft(composerTarget{Room: r2}, mxrich.MarkdownDraft("one\ntwo"))
		app.LayoutAnimation = nil
		a.selectRoom(r2)
		app.Advance(0)
		app.Advance(50 * time.Millisecond)
		if app.LayoutAnimation != nil {
			t.Fatalf("switching rooms triggered composer layout animation: %+v", app.LayoutAnimation)
		}
		if c := card(); c.ShownFrame != c.Frame || c.Frame.Size.Height <= compactCardH {
			t.Fatalf("room switch did not snap stacked draft: shown=%v frame=%v compact=%v", c.ShownFrame, c.Frame, compactCardH)
		}

		// Subsequent edits in the new room animate normally.
		app.Advance(time.Second)
		draftH := card().Frame.Size.Height
		a.composer.setText("")
		app.Advance(50 * time.Millisecond)
		if shown := card().ShownFrame.Size.Height; shown <= compactCardH || shown >= draftH {
			t.Fatalf("clearing draft after room switch did not animate: shownH=%v compact=%v draft=%v", shown, compactCardH, draftH)
		}
	})

	t.Run("reduce motion", func(t *testing.T) {
		a, app, _ := newComposerMotionTestApp(t, core.Environment{Locale: "en-US", ReduceMotion: true})
		card := func() *nsgotest.View { return app.Find("id:chat-composer").Children[0] }

		app.LayoutAnimation = nil
		a.composer.setText("one\ntwo")
		app.Advance(0)
		if app.LayoutAnimation != nil {
			t.Fatalf("reduced motion triggered composer layout animation: %+v", app.LayoutAnimation)
		}
		if c := card(); c.ShownFrame != c.Frame {
			t.Fatalf("reduced motion did not snap composer: shown=%v frame=%v", c.ShownFrame, c.Frame)
		}
	})
}

func TestChatTimelineResizePolicyIsIdempotentUntilLayout(t *testing.T) {
	a := &App{}
	a.chatView = newChatView(a)
	a.chatView.model = &chatTimelineModel{EventToRow: map[id.EventID]int{"$reply": 3}}
	var policy func() core.ListResizePolicy
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.chatView.BindSignals(cx)
		a.composer = newComposerState(cx)
		policy = a.chatTimelineResizePolicy(cx)
		return core.View{}
	})

	a.composer.replyTo.Set(&state.ReplyRef{EventID: "$reply"})
	app.Settle()
	if got := policy().Target; got == nil || got.Index != 3 {
		t.Fatalf("reply target = %+v, want row 3", got)
	}
	a.composer.replyTo.Set(nil)
	app.Settle()
	for i := range 2 {
		got := policy()
		if got.Anchor != core.ListResizeKeepEnd || got.Target == nil || got.Target.Index != 3 {
			t.Fatalf("closing query %d: anchor %v, target %+v, want KeepEnd at row 3", i+1, got.Anchor, got.Target)
		}
	}
	a.chatView.OnLayout(a.chatView.bindCx, core.Bounds{Size: core.Size{Width: 390, Height: 600}})
	if got := policy().Target; got != nil {
		t.Fatalf("reply target after layout = %+v, want nil", got)
	}
}

func TestComposerResizePushesScrolledTimeline(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected free scrolling half a screen above the bottom")
	}
	y0, _, vpH0 := a.chatView.Metrics()
	gap0 := chatBottomGap(a)

	app.Type(composerEditorSel, "one")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "two")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "three")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "four")
	app.Settle()
	y1, _, vpH1 := a.chatView.Metrics()
	if vpH1 >= vpH0 {
		t.Fatalf("composer did not grow: viewport %v -> %v", vpH0, vpH1)
	}
	if gap := chatBottomGap(a); gap != gap0 || y1 != y0+vpH0-vpH1 {
		t.Fatalf("growing composer: gap %v -> %v, scrollY %v -> %v", gap0, gap, y0, y1)
	}

	app.Key("mod+a")
	app.Key("backspace")
	app.Settle()
	y2, _, vpH2 := a.chatView.Metrics()
	if vpH2 != vpH0 {
		t.Fatalf("composer did not shrink back: viewport %v -> %v", vpH0, vpH2)
	}
	if gap := chatBottomGap(a); gap != gap0 || y2 != y0 {
		t.Fatalf("shrinking composer: gap %v -> %v, scrollY %v -> %v", gap0, gap, y0, y2)
	}
}

func TestComposerResizeKeepsBottomWhileFollowing(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	if !a.chatView.IsFollowingBottom() || chatBottomGap(a) != 0 {
		t.Fatalf("expected to rest at the bottom, gap %v", chatBottomGap(a))
	}
	app.Type(composerEditorSel, "one")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "two")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "three")
	app.Key("shift+enter")
	app.Type(composerEditorSel, "four")
	app.Settle()
	if gap := chatBottomGap(a); gap != 0 {
		t.Fatalf("growing composer left the bottom: gap %v", gap)
	}
}

func TestWindowResizeKeepsTopOfScrolledTimeline(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	y0, _, vpH0 := a.chatView.Metrics()

	app.Resize(900, 540)
	app.Settle()
	y1, _, vpH1 := a.chatView.Metrics()
	if vpH1 >= vpH0 || y1 != y0 {
		t.Fatalf("window resize: viewport %v -> %v, scrollY %v -> %v", vpH0, vpH1, y0, y1)
	}
}

func newMobileReplyResizeApp(t *testing.T, saved ...state.ReadPosition) (*App, *nsgotest.App, []*state.Message, core.Environment) {
	t.Helper()
	rid := id.RoomID("!reply-kb:example.org")
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msgs := make([]*state.Message, 80)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$rk%d", i)),
			RoomID:     rid,
			Sender:     id.UserID(fmt.Sprintf("@u%d:example.org", i%5)),
			SenderName: fmt.Sprintf("User %d", i%5),
			MsgType:    "m.text",
			Body:       fmt.Sprintf("Message %d", i),
			Timestamp:  t0.Add(time.Duration(i) * time.Minute),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyKB"}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
		for _, pos := range saved {
			s.ReadPositions[rid] = pos
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	env := core.Environment{
		Locale:           "en-US",
		OS:               core.OSAndroid,
		KeyboardHeight:   0,
		KeyboardDuration: 250 * time.Millisecond,
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 820), nsgotest.Environment(env))
	app.Advance(0)
	if a.isSinglePane() {
		a.activePane.Set(paneChat)
		app.Advance(0)
	}
	app.Settle()
	return a, app, msgs, env
}

func rowScreenSpan(a *App, evID id.EventID) (top, bottom core.Points, ok bool) {
	view := a.chatView
	index := view.modelSig.GetUntracked().IndexByEventID(evID)
	start, size, ok := view.ref.ListItemRange(index)
	if !ok || size <= 0 {
		return 0, 0, false
	}
	_, scrollY, ok := view.committedListPosition()
	if !ok {
		return 0, 0, false
	}
	top = start - scrollY
	return top, top + size, true
}

func TestReplyKeyboardDoesNotPushUnoccludedMessage(t *testing.T) {
	a, app, msgs, env := newMobileReplyResizeApp(t)
	y0, _, vpH0 := a.chatView.Metrics()

	// Find a visible message well above where a 350pt keyboard + reply banner will sit.
	var target *state.Message
	for _, m := range msgs {
		top, bot, ok := rowScreenSpan(a, m.EventID)
		if ok && top >= 20 && bot <= vpH0-440 {
			target = m
			break
		}
	}
	if target == nil {
		t.Fatal("failed to find an unoccluded visible message near the top")
	}

	a.startReplyToMessage(a.composer, target)
	app.Advance(0)
	env.KeyboardHeight = 350
	app.SetEnvironment(env)
	app.Settle()

	y1, _, vpH1 := a.chatView.Metrics()
	if y1 != y0 {
		t.Fatalf("unoccluded reply target was pushed upward: scrollY %v -> %v", y0, y1)
	}
	top, bot, ok := rowScreenSpan(a, target.EventID)
	if !ok || top < 0 || bot > vpH1 {
		t.Fatalf("reply target not visible after keyboard open: span=[%v,%v] vpH=%v", top, bot, vpH1)
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	if y2, _, _ := a.chatView.Metrics(); y2 != y0 {
		t.Fatalf("closing keyboard shifted unpushed scrollY: %v -> %v", y0, y2)
	}

	a.composer.replyTo.Set(nil)
	app.Settle()
	if gap := chatBottomGap(a); gap < -0.01 || gap > 0.01 || !a.chatView.IsFollowingBottom() {
		t.Fatalf("back at the end without the reply: gap %v, following %v", gap, a.chatView.IsFollowingBottom())
	}
}

func TestReplyKeyboardKeepsOccludedMessageVisible(t *testing.T) {
	a, app, msgs, env := newMobileReplyResizeApp(t)
	y0, _, vpH0 := a.chatView.Metrics()

	// Find a message in the lower-middle that will be occluded by a 350pt keyboard
	// (so it must be nudged up), but would be pushed off the top if shifted by 350pt.
	var target *state.Message
	for _, m := range msgs {
		top, bot, ok := rowScreenSpan(a, m.EventID)
		if ok && top >= vpH0-420 && bot > vpH0-350 && bot < vpH0-120 {
			target = m
			break
		}
	}
	if target == nil {
		t.Fatal("failed to find a lower-middle message that keyboard would occlude")
	}

	a.startReplyToMessage(a.composer, target)
	app.Advance(0)
	env.KeyboardHeight = 350
	app.SetEnvironment(env)
	app.Settle()

	y1, _, vpH1 := a.chatView.Metrics()
	if y1 <= y0 {
		t.Fatalf("expected occluded reply target to be nudged upward: scrollY %v -> %v", y0, y1)
	}
	if y1 >= y0+350 {
		t.Fatalf("expected minimal nudge rather than full keyboard push: scrollY %v -> %v", y0, y1)
	}
	top, bot, ok := rowScreenSpan(a, target.EventID)
	if !ok || top < 0 || bot > vpH1 {
		t.Fatalf("occluded reply target not kept visible: span=[%v,%v] vpH=%v", top, bot, vpH1)
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	if y2, _, _ := a.chatView.Metrics(); y2 != y0 {
		t.Fatalf("closing keyboard did not restore scrollY: got %v want %v", y2, y0)
	}
}

func TestEditKeyboardRestoresHistory(t *testing.T) {
	a, app, msgs, env := newMobileReplyResizeApp(t)
	target := msgs[len(msgs)/2]
	index := a.chatView.modelSig.GetUntracked().IndexByEventID(target.EventID)
	a.chatView.ScrollToIndexAt(index, 0.7, 0, false, false)
	app.Settle()
	y0, _, height := a.chatView.Metrics()

	a.composer.editing.Set(&state.EditRef{EventID: target.EventID, RoomID: target.RoomID, OrigBody: target.Body})
	env.KeyboardHeight = 350
	app.SetEnvironment(env)
	y1, _, reduced := a.chatView.Metrics()
	if top, bottom, ok := rowScreenSpan(a, target.EventID); !ok || top < 0 || math.Abs(float64(bottom-(reduced-uiPt(8)))) > 0.01 || y1 <= y0 {
		t.Fatalf("edit target span=[%v,%v] viewport=%v scrollY=%v -> %v", top, bottom, reduced, y0, y1)
	}

	a.composer.editing.Set(nil)
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	if y2, _, restored := a.chatView.Metrics(); math.Abs(float64(y2-y0)) > 0.01 || math.Abs(float64(restored-height)) > 0.01 || a.chatView.IsFollowingBottom() {
		t.Fatalf("closing edit changed reading position: scrollY=%v -> %v viewport=%v -> %v", y0, y2, height, restored)
	}
}

func TestReplyKeyboardRaisesLastMessageAtBottom(t *testing.T) {
	a, app, msgs, env := newMobileReplyResizeApp(t)
	// Opening the keyboard here shrinks the viewport past the list's overscan.
	app.Resize(390, 740)
	app.Settle()
	last := msgs[len(msgs)-1]
	y0, _, _ := a.chatView.Metrics()

	// Reply to the very last message while at the bottom and open the keyboard:
	// the last message must rise cleanly above the reply banner + keyboard.
	a.startReplyToMessage(a.composer, last)
	app.Advance(0)
	env.KeyboardHeight = 350
	app.SetEnvironment(env)
	app.Settle()

	y1, _, vpH1 := a.chatView.Metrics()
	if y1 <= y0+200 {
		t.Fatalf("expected last message to be pushed up with keyboard: scrollY %v -> %v", y0, y1)
	}
	top, bot, ok := rowScreenSpan(a, last.EventID)
	if !ok || top < 0 || bot > vpH1+1 {
		t.Fatalf("last message not kept above reply banner + keyboard: span=[%v,%v] vpH=%v", top, bot, vpH1)
	}

	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	a.composer.replyTo.Set(nil)
	app.Settle()
	if gap := chatBottomGap(a); gap < -0.01 || gap > 0.01 || !a.chatView.IsFollowingBottom() {
		t.Fatalf("expected timeline back at bottom after closing keyboard and reply: gap=%v following=%v", gap, a.chatView.IsFollowingBottom())
	}
}

// A room reopened at its saved reading position is still held there when the
// user starts writing, yet the keyboard pushes it up like any timeline.
func TestKeyboardPushesRestoredReadingPosition(t *testing.T) {
	last := state.ReadPosition{EventID: "$rk79", Timestamp: time.Date(2026, 12, 10, 13, 19, 0, 0, time.UTC)}
	nearEnd, inHistory := last, last
	nearEnd.ScrollAnchorID, nearEnd.ScrollAnchorOffset = "$rk69", 14
	inHistory.ScrollAnchorID, inHistory.ScrollAnchorOffset = "$rk40", 5
	for _, tc := range []struct {
		name  string
		saved state.ReadPosition
		panel bool
	}{
		{"keyboard near the end", nearEnd, false},
		{"keyboard in the history", inHistory, false},
		{"emoji panel in the history", inHistory, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app, _, env := newMobileReplyResizeApp(t, tc.saved)
			// Narrow enough for the emoji panel.
			app.Resize(390, 820)
			app.Settle()
			y0, _, vpH0 := a.chatView.Metrics()
			_, anchor, offset, ok := a.chatView.TopPosition()
			if !ok || anchor != tc.saved.ScrollAnchorID || !near(offset, core.Points(tc.saved.ScrollAnchorOffset)) || a.chatView.IsFollowingBottom() {
				t.Fatalf("restored %s at %v, want %s at %v without following the end", anchor, offset, tc.saved.ScrollAnchorID, tc.saved.ScrollAnchorOffset)
			}

			if tc.panel {
				app.Press("id:composer-emoji-button")
			} else {
				env.KeyboardHeight = 350
				app.SetEnvironment(env)
			}
			app.Settle()
			y1, _, vpH1 := a.chatView.Metrics()
			if vpH1 >= vpH0-200 {
				t.Fatalf("composer did not rise: viewport %v -> %v", vpH0, vpH1)
			}
			if y1+vpH1 != y0+vpH0 {
				t.Fatalf("rising composer covered %v of the messages above it", y0+vpH0-y1-vpH1)
			}

			if tc.panel {
				app.Back()
			} else {
				env.KeyboardHeight = 0
				app.SetEnvironment(env)
			}
			app.Settle()
			if y2, _, vpH2 := a.chatView.Metrics(); y2 != y0 || vpH2 != vpH0 {
				t.Fatalf("closing composer changed reading position: scrollY=%v -> %v viewport=%v -> %v", y0, y2, vpH0, vpH2)
			}
		})
	}
}

// Closing the emoji panel can bring the end of the timeline into view without
// any scrolling. The timeline follows new messages from there again.
func TestClosedEmojiPanelFollowsNewMessages(t *testing.T) {
	a, app, msgs, _ := newMobileReplyResizeApp(t)
	// Narrow enough for the emoji panel.
	app.Resize(390, 820)
	app.Settle()
	last := msgs[len(msgs)-1]
	receive := func(n int) id.EventID {
		m := *last
		m.EventID = id.EventID(fmt.Sprintf("$new%d", n))
		m.Timestamp = last.Timestamp.Add(time.Duration(n) * time.Minute)
		a.store.WithLock(func(s *state.Store) { s.UpsertMessageLocked(m.RoomID, &m) })
		a.NotifyStateChanged()
		app.Settle()
		return m.EventID
	}
	lastRead := func() (read id.EventID) {
		a.store.WithRLock(func(s *state.Store) { read = s.ReadPositions[last.RoomID].EventID })
		return read
	}

	app.Press("id:composer-emoji-button")
	app.Settle()
	y, _, _ := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: y - 60})
	app.Settle()
	first := receive(1)
	if a.chatView.IsFollowingBottom() || lastRead() == first {
		t.Fatal("followed a new message while scrolled up")
	}

	app.Back()
	app.Settle()
	if gap := chatBottomGap(a); gap != 0 {
		t.Fatalf("expected the end of the timeline in view, gap %v", gap)
	}
	if got := lastRead(); got != first {
		t.Errorf("read up to %s with %s in view", got, first)
	}
	second := receive(2)
	if gap, got := chatBottomGap(a), lastRead(); gap != 0 || got != second {
		t.Errorf("new message not followed: gap %v, read up to %s", gap, got)
	}
}

func TestSelectionToolbarDoesNotPushScrolledTimeline(t *testing.T) {
	a, app, _, _, msgs := newJumpBackTestApp(t, 80, 900, 600, nil)
	_, contentH, vpH := a.chatView.Metrics()
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: contentH - vpH - vpH/2})
	app.Advance(0)
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected free scrolling above the bottom")
	}
	y0, _, _ := a.chatView.Metrics()

	a.toggleMessageSelection(msgs[len(msgs)-10].EventID)
	app.Settle()
	if y1, _, _ := a.chatView.Metrics(); y1 != y0 {
		t.Fatalf("entering selection mode pushed scrolled timeline: scrollY %v -> %v", y0, y1)
	}

	a.clearMessageSelection()
	app.Settle()
	if y2, _, _ := a.chatView.Metrics(); y2 != y0 {
		t.Fatalf("exiting selection mode shifted scrolled timeline: scrollY %v -> %v", y0, y2)
	}
}
