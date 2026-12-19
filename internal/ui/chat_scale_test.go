// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/state"
)

func estimateChatRowHeight(r chatRow, width core.Points) core.Points {
	l := newChatLayout()
	l.viewportW = width
	return l.estimateChatRowHeight(r)
}

func TestChatScaleMedia(t *testing.T) {
	for _, tc := range []struct {
		scale       float32
		sticker     bool
		avail, w, h core.Points
	}{
		{0.5, false, 0, 180, 135}, {1, false, 0, 360, 270}, {2, false, 0, 720, 540}, {2, true, 0, 360, 270}, {2, false, messageContentWidth(328), 240, 180}, {2, true, 40, 40, 30},
	} {
		w, h := inlineImageBoxSizeScaled(800, 600, tc.sticker, tc.scale, tc.avail)
		if w != tc.w || h != tc.h {
			t.Errorf("%+v: got %v x %v", tc, w, h)
		}
	}
	if w, h := inlineImageBoxSizeScaled(20, 15, false, 0.5, 0); w != 40 || h != 30 {
		t.Fatalf("small image: %v x %v", w, h)
	}
	items := []state.MediaItem{{Type: "m.image"}, {Type: "m.video"}, {Type: "m.file"}}
	for _, tc := range []struct {
		image, text              float32
		avail, width, tile, file core.Points
	}{
		{1, 1, 0, 420, 132, 54}, {2, 1.5, 210, 210, 66, 81}, {0.5, 0.75, 500, 210, 66, 54}, {2, 1, 0, 840, 264, 54},
	} {
		m := galleryLayoutMetrics(tc.image, tc.text, tc.avail)
		if m.width != tc.width || m.tileH != tc.tile || galleryHeight(items, m) != tc.tile+tc.file+2*galleryGap {
			t.Errorf("%+v: got %+v", tc, m)
		}
	}
}

func TestChatScaleComposer(t *testing.T) {
	for _, tc := range []struct {
		scale                       float32
		line, single, double, limit core.Points
	}{{0.75, 15, 27, 42, 120}, {1, 20, 32, 52, 160}, {1.5, 30, 42, 72, 240}} {
		for content, want := range map[core.Points]core.Points{tc.line * 1.4: tc.single, tc.line * 2: tc.double, 500: tc.limit} {
			if got := composerHeightForContentScaled(content, tc.scale); got != want {
				t.Errorf("scale %v, content %v: got %v, want %v", tc.scale, content, got, want)
			}
		}
	}
}

func TestChatScaleKeepsDraft(t *testing.T) {
	a, app, _, _, _ := newJumpBackTestApp(t, 2, 1000, 680, nil)
	app.Type("text:Message General", "draft")
	app.Advance(0)
	input := app.Find("text:draft")
	beforeID, h := input.ID, input.Frame.Size.Height
	a.setChatTextScale(150)
	app.Settle()
	after := app.Find("text:draft")
	if after.ID != beforeID || !after.Focused || after.Frame.Size.Height <= h || a.composer.text.GetUntracked() != "draft" {
		t.Fatalf("draft input %v -> %v, focused=%v height=%v -> %v", beforeID, after.ID, after.Focused, h, after.Frame.Size.Height)
	}
}

func TestChatScaleReflow(t *testing.T) {
	const room = "!scale:example.org"
	msgs := make([]*state.Message, 100)
	for i := range msgs {
		msgs[i] = &state.Message{RoomID: room, EventID: id.EventID(fmt.Sprintf("$%d", i)), Sender: "@test:example.org", Body: "A long test message with enough words to wrap when the font grows."}
	}
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: room, Raw: msgs}), false)
	v.ScrollToIndexAt(40, 0, -15, false, false)
	v.ClearPin()
	key, y, ok := v.layout.TopAnchor(v.scrollY)
	if !ok {
		t.Fatal("no anchor")
	}
	before := v.layout.TotalHeight()
	v.OnScaleChanged(1.5, 1)
	if v.layout.TotalHeight() <= before || v.layout.OffsetAt(v.model.IndexByKey(key))-v.scrollY != y {
		t.Fatal("reflow moved anchor or failed to grow rows")
	}
	v.restored = true
	v.mode = chatModeFollowBottom
	v.scrollY = v.layout.MaxScrollY()
	v.OnScaleChanged(0.75, 1)
	if v.scrollY != v.layout.MaxScrollY() {
		t.Fatalf("lost bottom: %v / %v", v.scrollY, v.layout.MaxScrollY())
	}
}

func TestChatScaleTopic(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.chatTextScale = core.NewSignal(cx, 100)
		return core.View{Children: []core.Node{core.View{TestID: "topic", Children: []core.Node{a.detailsTopic(cx, "A **room** topic with more than one line of text to check wrapping.")}}}}
	}, nsgotest.Size(300, 400))
	before := app.Find("id:topic").Frame.Size
	a.setChatTextScale(150)
	app.Advance(0)
	if after := app.Find("id:topic").Frame.Size; before.Height == 0 || before != after {
		t.Fatalf("topic changed from %v to %v", before, after)
	}
}

func TestChatScaleControls(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	a.openSettingsTab("interface")
	app.Advance(0)
	const text = "id:settings-chat-text-scale-thumb"
	const image = "id:settings-chat-image-scale-thumb"
	const reset = "id:settings-chat-text-scale-reset"
	if !app.Find(reset).Props.Disabled {
		t.Fatal("reset enabled at 100%")
	}
	app.Focus(text)
	app.Key("right")
	app.Advance(0)
	requireTexts(t, app, "105%")
	if app.Find(reset).Props.Disabled {
		t.Fatal("reset disabled after change")
	}
	thumb := app.Find(text).ID
	a.setLanguage(a.rootCx, "zh-Hans")
	app.Advance(0)
	if got := app.Find(text); got.ID != thumb || got.Props.Label != "文字缩放" {
		t.Fatalf("thumb changed or label stale: %v %s", got.ID, got.Props.Label)
	}
	app.Focus(image)
	app.Key("end")
	app.Advance(300 * time.Millisecond)
	requireTexts(t, app, "200%")
	a.prefsStore.Flush()
	if p := configtest.LoadPreferences(t, dir); p.ChatTextScale != 105 || p.ChatImageScale != 200 {
		t.Fatalf("persisted scales: %d %d", p.ChatTextScale, p.ChatImageScale)
	}
	app.Drag(image, core.Point{X: -35}, core.Point{X: -60})
	app.Advance(0)
	if got := a.chatImageScalePct(); got >= 200 || got%10 != 0 {
		t.Fatalf("image drag: %d", got)
	}
	app.Press("id:settings-chat-image-scale-reset")
	app.Advance(0)
	if a.chatImageScalePct() != 100 {
		t.Fatal("image reset failed")
	}
	app.Press(reset)
	app.Advance(0)
	if a.chatTextScalePct() != 100 || !app.Find(reset).Props.Disabled {
		t.Fatal("reset failed")
	}
	a.prefsStore.Flush()
}

func TestChatScaleThread(t *testing.T) {
	a, app, _, rid, msgs := newJumpBackTestApp(t, 1, 1300, 760, func(s *state.Store, rid id.RoomID, msgs []*state.Message) {
		replies := []*state.Message{msgs[0]}
		for i := range 40 {
			replies = append(replies, &state.Message{RoomID: rid, EventID: id.EventID(fmt.Sprintf("$thread%d", i)), Sender: "@alice:example.org", Body: fmt.Sprintf("Reply %d", i), Timestamp: msgs[0].Timestamp.Add(time.Duration(i+1) * time.Minute)})
		}
		s.ThreadTimelines[rid] = &state.ThreadTimeline{RootID: msgs[0].EventID, Session: 1, Messages: replies, HistoryStart: state.HistoryReached}
	})
	a.openThread(rid, msgs[0].EventID)
	app.Settle()
	const scroll = "id:thread-timeline-scroll"
	gap := func() core.Points {
		frame := app.Find(scroll).WindowFrame()
		last := app.Find("text:Reply 39").WindowFrame()
		return frame.Origin.Y + frame.Size.Height - last.Origin.Y - last.Size.Height
	}
	app.Scroll(scroll, 5000)
	app.Settle()
	before := gap()
	a.setChatTextScale(150)
	app.Settle()
	if after := gap(); after > before+2 || after < before-2 {
		t.Fatalf("thread bottom gap: %v -> %v", before, after)
	}
	app.Scroll(scroll, -200)
	app.Settle()
	a.setChatTextScale(125)
	app.Settle()
	if gap() > -50 {
		t.Fatalf("thread followed bottom after manual scroll: %v", gap())
	}
}

func TestChatMessageGroupGapControlAndLayout(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!groupgap:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "GroupGap"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$g1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "First group",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$g2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Second group",
			Timestamp:  t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	app.Settle()

	scroll := app.Find("id:chat-timeline-scroll")
	groupDelta := func() core.Points {
		return app.Find("text:Bob").WindowFrame().Origin.Y - app.Find("text:Alice").WindowFrame().Origin.Y
	}
	checkBobAvatar := func(when string) {
		t.Helper()
		nameY := app.Find("text:Bob").WindowFrame().Origin.Y
		avatar := app.FindMounted("id:sticky-avatar:$g2")
		avatarY := avatar.WindowFrame().Origin.Y + scroll.StickyShift(avatar.ID)
		if want := nameY + messageAvatarMarginTop; avatarY < want-1 || avatarY > want+1 {
			t.Fatalf("%s: Bob avatar y=%.1f, want %.1f", when, avatarY, want)
		}
	}

	dDefault := groupDelta()
	checkBobAvatar("default 14pt")

	a.setChatMessageGroupGap(24)
	app.Settle()
	if got := groupDelta() - dDefault; got < 9 || got > 11 {
		t.Fatalf("delta increase from 14pt to 24pt = %.1f, want ~10", got)
	}
	checkBobAvatar("24pt")

	a.setChatMessageGroupGap(0)
	app.Settle()
	if got := dDefault - groupDelta(); got < 13 || got > 15 {
		t.Fatalf("delta decrease from 14pt to 0pt = %.1f, want ~14", got)
	}
	checkBobAvatar("0pt")

	// Verify slider + reset + persistence in Appearance settings.
	a.openSettingsTab("interface")
	app.Advance(0)
	const slider = "id:settings-chat-message-group-gap-thumb"
	const reset = "id:settings-chat-message-group-gap-reset"
	requireTexts(t, app, "0 pt")
	if app.Find(reset).Props.Disabled {
		t.Fatal("reset disabled at 0 pt")
	}
	a.prefsStore.Flush()
	if got := configtest.LoadPreferences(t, dir).ChatMessageGroupGap; got != 0 {
		t.Fatalf("persisted 0 pt gap = %d, want 0", got)
	}
	app.Focus(slider)
	app.Key("right")
	app.Advance(0)
	requireTexts(t, app, "2 pt")
	app.Press(reset)
	app.Advance(0)
	if a.chatMessageGroupGapVal() != config.DefaultChatMessageGroupGap || !app.Find(reset).Props.Disabled {
		t.Fatalf("reset failed: gap=%d disabled=%v", a.chatMessageGroupGapVal(), app.Find(reset).Props.Disabled)
	}
	a.prefsStore.Flush()
}
