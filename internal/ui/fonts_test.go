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

func TestCustomFontsInheritanceAndOverrides(t *testing.T) {
	dir := t.TempDir()
	const roomID = id.RoomID("!fonts:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[roomID] = &state.Room{
			ID:           roomID,
			Name:         "General",
			HistoryStart: state.HistoryReached,
		}
		m := &state.Message{
			RoomID:        roomID,
			EventID:       "$m1",
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			SenderAbbr:    "A",
			Body:          "Hello inline_code",
			FormattedBody: "<p>Hello <code>inline_code</code></p>",
			Timestamp:     time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		}
		s.UpsertMessageLocked(roomID, m)
	})

	prefsStore := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, prefsStore, st)
	a.initialRoom = roomID
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{
		Locale: "en-US",
		OS:     core.OSLinux,
		Idiom:  core.IdiomDesktop,
	}))
	app.Settle()

	app.Type(composerEditorSel, "draft text")
	app.Advance(0)
	composerBefore := app.Find(composerEditorSel)
	composerID := composerBefore.ID

	checkFonts := func(step, wantUI, wantChat, wantMono string) {
		t.Helper()
		if got := app.Find("text:Home").TextStyle.Font.Family; got != wantUI {
			t.Errorf("%s: UI text font = %q, want %q", step, got, wantUI)
		}
		if got := app.Find("text:Hello inline_code").TextStyle.Font.Family; got != wantChat {
			t.Errorf("%s: chat body font = %q, want %q", step, got, wantChat)
		}
		if got := app.SpanStyle("text:inline_code").Font.Family; got != wantMono {
			t.Errorf("%s: inline code font = %q, want %q", step, got, wantMono)
		}
		if got := app.Find("id:composer-editor >> id:rich-editor-content >> text:draft text").TextStyle.Font.Family; got != wantChat {
			t.Errorf("%s: composer font = %q, want %q", step, got, wantChat)
		}
	}

	checkFonts("default", "", "", core.FontMonospace)

	a.setUIFontFamily("Inter")
	app.Settle()
	checkFonts("ui=Inter", `"Inter", system-ui`, `"Inter", system-ui`, core.FontMonospace)

	a.setChatFontFamily("Literata")
	app.Settle()
	checkFonts("ui=Inter,chat=Literata", `"Inter", system-ui`, `"Literata", "Inter", system-ui`, core.FontMonospace)

	a.setMonoFontFamily("JetBrains Mono")
	app.Settle()
	checkFonts("all three", `"Inter", system-ui`, `"Literata", "Inter", system-ui`, `"JetBrains Mono", monospace`)

	a.setUIFontFamily("")
	app.Settle()
	checkFonts("chat+mono only", "", `"Literata", system-ui`, `"JetBrains Mono", monospace`)
	if got := a.effectiveUIFontFamilyOverride(); got != "system-ui" {
		t.Errorf("effectiveUIFontFamilyOverride() = %q, want system-ui", got)
	}

	composerAfter := app.Find(composerEditorSel)
	if composerAfter.ID != composerID || !composerInputFocused(app) || a.composer.text.GetUntracked() != "draft text" {
		t.Fatalf("composer lost state across font switch: id %v -> %v, focused=%v, text=%q",
			composerID, composerAfter.ID, composerInputFocused(app), a.composer.text.GetUntracked())
	}

	prefsStore.Flush()
	loaded := configtest.LoadPreferences(t, dir)
	if loaded.FontFamily != "" || loaded.ChatFontFamily != "Literata" || loaded.MonoFontFamily != "JetBrains Mono" {
		t.Fatalf("persisted fonts = (%q, %q, %q)", loaded.FontFamily, loaded.ChatFontFamily, loaded.MonoFontFamily)
	}
}

func TestTopicInheritsUIFontNotChatFont(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.initPrefs(cx)
		a.setUIFontFamily("Inter")
		a.setChatFontFamily("Literata")
		a.setMonoFontFamily("Fira Code")
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{FontFamily: a.effectiveUIFontFamily()}
			},
			Children: []core.Node{a.detailsTopic(cx, "Topic with `code_sample`")},
		}
	}, nsgotest.Size(360, 200))
	app.Settle()

	if got := app.Find("text:Topic with code_sample").TextStyle.Font.Family; got != `"Inter", system-ui` {
		t.Fatalf("topic font = %q, want %q", got, `"Inter", system-ui`)
	}
	if got := app.SpanStyle("text:code_sample").Font.Family; got != `"Fira Code", monospace` {
		t.Fatalf("topic code font = %q, want %q", got, `"Fira Code", monospace`)
	}
}

func TestChatFontChangeReflow(t *testing.T) {
	const room = "!font-reflow:example.org"
	msgs := make([]*state.Message, 100)
	for i := range msgs {
		msgs[i] = &state.Message{
			RoomID:  room,
			EventID: id.EventID(fmt.Sprintf("$%d", i)),
			Sender:  "@test:example.org",
			Body:    "Message body for testing font reflow height invalidation.",
		}
	}
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: room, Raw: msgs}), false)
	v.ScrollToIndexAt(40, 0, -15, false, false)
	v.ClearPin()

	// Seed an unmounted row's cached measured height well outside the window.
	unmountedKey := v.model.Rows[0].Key
	v.layout.heights[unmountedKey] = 123

	key, y, ok := v.layout.TopAnchor(v.scrollY)
	if !ok {
		t.Fatal("no top anchor")
	}
	v.OnFontChanged()
	if _, stillCached := v.layout.heights[unmountedKey]; stillCached {
		t.Fatal("OnFontChanged did not invalidate unmounted row height")
	}
	if gotY := v.layout.OffsetAt(v.model.IndexByKey(key)) - v.scrollY; gotY != y {
		t.Fatalf("OnFontChanged shifted anchor: got %v, want %v", gotY, y)
	}

	v.restored = true
	v.mode = chatModeFollowBottom
	v.scrollY = v.layout.MaxScrollY()
	v.OnFontChanged()
	if v.scrollY != v.layout.MaxScrollY() {
		t.Fatalf("OnFontChanged lost bottom follow: %v / %v", v.scrollY, v.layout.MaxScrollY())
	}
}
