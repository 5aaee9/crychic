// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newEmojiPanelTestApp(t *testing.T, env core.Environment, width, height core.Points) (*App, *nsgotest.App) {
	t.Helper()
	const rid = id.RoomID("!panel:example.org")
	a, app := newMobileFullScreenTestApp(t, env, width, height, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 3)
	})
	a.selectRoom(rid)
	app.Settle()
	return a, app
}

func composerCardBottom(t *testing.T, app *nsgotest.App) core.Points {
	t.Helper()
	f := app.Find("id:chat-composer >> role:textbox >> nth=0").WindowFrame()
	return f.Origin.Y + f.Size.Height
}

func visibleEmojiPanelHeight(t *testing.T, app *nsgotest.App, safeBottomY core.Points) core.Points {
	t.Helper()
	panel := app.Find("id:composer-emoji-panel").WindowFrame()
	return safeBottomY - panel.Origin.Y
}

func TestMobileEmojiPanelTradesPlacesWithKeyboard(t *testing.T) {
	for _, os := range []core.OS{core.OSIOS, core.OSAndroid} {
		t.Run(string(os), func(t *testing.T) {
			env := core.Environment{OS: os, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
			a, app := newEmojiPanelTestApp(t, env, 390, 844)
			input := "id:chat-composer >> role:textbox >> nth=0"

			app.Press(input)
			env.KeyboardHeight = 336
			app.SetEnvironment(env)
			app.Settle()
			withKeyboard := composerCardBottom(t, app)

			app.Press("id:composer-emoji-button")
			app.Settle()
			if len(app.Query("id:composer-emoji-hover")) != 0 {
				t.Fatal("mobile emoji button opened the card above the input")
			}
			// Across every intermediate IME close frame the composer stays put
			// and the dock's keyboard floor prevents a tree-wide LayoutKeyboard bounce.
			for _, kb := range []core.Points{336, 240, 120, 40, 0} {
				app.LayoutAnimation = nil
				env.KeyboardHeight = kb
				env.KeyboardDuration = 250 * time.Millisecond
				app.SetEnvironment(env)
				app.Settle()
				if app.LayoutAnimation != nil {
					t.Fatalf("keyboard->panel close frame (kb=%v) triggered LayoutAnimation %+v, want nil", kb, app.LayoutAnimation)
				}
				if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
					t.Fatalf("input bottom while keyboard closes (kb=%v) = %v, want %v", kb, got, withKeyboard)
				}
			}
			app.Advance(time.Second)

			panel := app.Find("id:composer-emoji-panel").WindowFrame()
			if panel.Origin.X != 0 || panel.Size.Width != 390 {
				t.Fatalf("panel frame = %+v, want the window's full width", panel)
			}
			bottomBar := app.Find("id:emoji-picker-bottom-bar").WindowFrame()
			if math.Abs(float64(bottomBar.Origin.Y+bottomBar.Size.Height-844)) > 0.5 {
				t.Fatalf("bottom bar bottom = %v, want flush with window bottom 844", bottomBar.Origin.Y+bottomBar.Size.Height)
			}
			searchBtn := app.Find("id:emoji-picker-search-button").WindowFrame()
			if bottom := searchBtn.Origin.Y + searchBtn.Size.Height; bottom > 844-34+0.5 {
				t.Fatalf("bottom bar button bottom = %v, want above the bottom safe area %v", bottom, 844-34)
			}
			if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
				t.Fatalf("input bottom with panel = %v, with keyboard %v: want it to stay put", got, withKeyboard)
			}
			if panel.Origin.Y < composerCardBottom(t, app) {
				t.Fatalf("panel top %v above the input's bottom %v", panel.Origin.Y, composerCardBottom(t, app))
			}
			app.Find("label:Show keyboard")

			// Picking keeps the panel open and fills the draft.
			app.Press(`id:composer-emoji-panel >> role:button >> text:"😀" >> nth=0`)
			app.Settle()
			if got := a.composer.text.Get(); got != "😀" {
				t.Fatalf("draft = %q after a pick, want the emoji", got)
			}
			app.Find("id:composer-emoji-panel")

			// The keyboard button brings the keyboard back in the panel's place.
			app.Press("id:composer-emoji-button")
			app.Settle()
			if !app.Find(input).Focused {
				t.Fatal("keyboard button did not focus the input")
			}
			// Across every intermediate IME open frame the composer stays put,
			// and the panel closes once the keyboard reaches full height.
			for _, kb := range []core.Points{40, 120, 240, 336} {
				env.KeyboardHeight = kb
				app.SetEnvironment(env)
				app.Settle()
				if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
					t.Fatalf("input bottom while keyboard opens (kb=%v) = %v, want %v", kb, got, withKeyboard)
				}
			}
			app.Advance(time.Second)
			if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
				t.Fatalf("input bottom once the keyboard took over = %v, want %v", got, withKeyboard)
			}
			if len(app.Query("id:composer-emoji-panel")) != 0 {
				t.Fatal("panel stayed open under the keyboard")
			}
			app.Find("label:Emojis & stickers")
		})
	}
}

func TestEmojiPredictiveBack(t *testing.T) {
	a, app := newEmojiPanelTestApp(t, mobileTestEnv(), 390, 844)
	app.Press("id:composer-emoji-button")
	app.Settle()
	height := func() core.Points { return app.Find("id:composer-emoji-panel").WindowFrame().Size.Height }
	top := func() core.Points { return app.Find("id:chat-composer").WindowFrame().Origin.Y }
	full, y := height(), top()
	gesture := app.StartBack(core.BackEdgeRight, 0)
	gesture.Progress(0.5)
	if height() < full/2-1 || height() > full/2+1 || top() <= y {
		t.Fatalf("preview: height %v -> %v, composer %v -> %v", full, height(), y, top())
	}
	gesture.Cancel()
	app.Settle()
	if !near(height(), full) || !near(top(), y) {
		t.Fatal("cancel did not restore panel and composer")
	}
	app.StartBack(core.BackEdgeLeft, 0.7).Finish()
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 || a.selectedRoom.Get() == "" {
		t.Fatal("back should only dismiss emoji")
	}
}

func TestMobileEmojiPanelClosesOnInputTapAndBack(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newEmojiPanelTestApp(t, env, 390, 844)
	input := "id:chat-composer >> role:textbox >> nth=0"

	app.Press("id:composer-emoji-button")
	app.Settle()
	app.Find("id:composer-emoji-panel")

	app.Press(input)
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Advance(time.Second)
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("tapping the input left the panel open")
	}
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()

	// Its own search opens on demand from the bottom bar and keeps a strip above the keyboard.
	app.Press("id:composer-emoji-button")
	app.Settle()
	app.Press("id:emoji-picker-search-button")
	app.Settle()
	app.Press("id:composer-emoji-panel >> role:textbox")
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Settle()
	if h, want := app.Find("id:composer-emoji-panel").WindowFrame().Size.Height, uiPt(emojiPanelSearchH); !near(h, want) {
		t.Fatalf("panel height while searching = %v, want %v", h, want)
	}
	app.Back()
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 1 {
		t.Fatal("back while searching closed the panel instead of the keyboard")
	}
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()
	app.Back()
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("back left the panel open")
	}
	if a.selectedRoom.Get() == "" {
		t.Fatal("back closing the panel also left the room")
	}
}

func TestNarrowDesktopEmojiPanelKeepsInputFocus(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Locale: "en-US"}
	_, app := newEmojiPanelTestApp(t, env, 360, 720)
	input := "id:chat-composer >> role:textbox >> nth=0"

	app.Press(input)
	app.Settle()
	app.Press("id:composer-emoji-button")
	app.Settle()
	app.Find("id:composer-emoji-panel")
	bar := app.Find("id:emoji-picker-bottom-bar").WindowFrame()
	if math.Abs(float64(bar.Origin.Y+bar.Size.Height-720)) > 0.5 {
		t.Fatalf("narrow desktop bottom bar bottom = %v, want flush with window bottom 720", bar.Origin.Y+bar.Size.Height)
	}
	if len(app.Query("id:composer-emoji-hover")) != 0 {
		t.Fatal("narrow window opened the card above the input")
	}
	if !app.Find(input).Focused {
		t.Fatal("opening the panel took the focus from the input")
	}
	app.Find("label:Emojis & stickers")

	app.Press("id:composer-emoji-button")
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("second press left the panel open")
	}

	app.Press("id:composer-emoji-button")
	app.Settle()
	app.Resize(1280, 720)
	app.Advance(time.Second)
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("panel stayed open after the window widened")
	}
}

func TestMobileEmojiPanelIgnoresClosingKeyboardAnimationAndPersistsHeight(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
	a, app := newEmojiPanelTestApp(t, env, 390, 844)
	input := "id:chat-composer >> role:textbox >> nth=0"

	// Open keyboard to 336pt and let it settle so the height persists.
	app.Press(input)
	env.KeyboardHeight = 336
	app.SetEnvironment(env)
	app.Advance(keyboardSettleDelay + 20*time.Millisecond)
	app.Settle()
	withKeyboard := composerCardBottom(t, app)

	if got := a.prefsStore.Get().KeyboardHeightPortrait; got != 336 {
		t.Fatalf("persisted KeyboardHeightPortrait = %d, want 336", got)
	}

	// Simulate Android IME closing animation frames shrinking toward 0.
	for _, h := range []core.Points{280, 190, 96, 24, 0} {
		env.KeyboardHeight = h
		app.SetEnvironment(env)
		app.Settle()
	}

	// Opening the emoji panel without the keyboard up must still match the
	// settled keyboard height (336 - 34 = 302), not a shrunken closing frame.
	app.Press("id:composer-emoji-button")
	app.Settle()
	if got := visibleEmojiPanelHeight(t, app, 844-34); math.Abs(float64(got-302)) > 0.5 {
		t.Fatalf("visible panel height opened without keyboard = %v, want 302", got)
	}
	if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
		t.Fatalf("input bottom without keyboard = %v, want %v", got, withKeyboard)
	}

	// A cold-started app seeded with the persisted height matches it before
	// the system keyboard has ever been shown.
	a2, app2 := newEmojiPanelTestApp(t, env, 390, 844)
	a2.prefsStore.Save(func(p *config.Preferences) { p.KeyboardHeightPortrait = 336 })
	a2.keyboardHeightPortrait = 336
	app2.Press("id:composer-emoji-button")
	app2.Settle()
	if got := visibleEmojiPanelHeight(t, app2, 844-34); math.Abs(float64(got-302)) > 0.5 {
		t.Fatalf("cold-start visible panel height = %v, want 302", got)
	}
}

func TestMobileEmojiPanelGrabberDragBackspaceAndSkinTone(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
	a, app := newEmojiPanelTestApp(t, env, 390, 844)
	a.keyboardHeightPortrait = 336
	const safeBottomY core.Points = 844 - 34

	app.Press("id:composer-emoji-button")
	app.Settle()

	collapsedH := visibleEmojiPanelHeight(t, app, safeBottomY)
	if math.Abs(float64(collapsedH-302)) > 0.5 {
		t.Fatalf("initial collapsed visible height = %v, want 302", collapsedH)
	}

	// Bottom bar fills to the window bottom with safe-area padding keeping
	// its interactive buttons above safeBottomY.
	bottomBar := app.Find("id:emoji-picker-bottom-bar").WindowFrame()
	if math.Abs(float64(bottomBar.Origin.Y+bottomBar.Size.Height-844)) > 0.5 {
		t.Fatalf("bottom bar bottom = %v, want 844", bottomBar.Origin.Y+bottomBar.Size.Height)
	}
	searchBtn := app.Find("id:emoji-picker-search-button").WindowFrame()
	if searchBtn.Origin.Y+searchBtn.Size.Height > safeBottomY+0.5 {
		t.Fatalf("bottom bar search button bottom = %v, want <= %v", searchBtn.Origin.Y+searchBtn.Size.Height, safeBottomY)
	}
	if !app.Find("id:composer-emoji-panel").Props.PanScrollHandoffUp {
		t.Fatal("collapsed panel should enable PanScrollHandoffUp")
	}

	// Pick an emoji, then remove it with the bottom-bar Backspace button.
	app.Press(`id:composer-emoji-panel >> role:button >> text:"😀" >> nth=0`)
	app.Settle()
	if got := a.composer.text.Get(); got != "😀" {
		t.Fatalf("draft = %q after pick, want 😀", got)
	}
	app.Press("id:emoji-picker-backspace-button")
	app.Settle()
	if got := a.composer.text.Get(); got != "" {
		t.Fatalf("draft = %q after backspace, want empty", got)
	}

	// Long-pressing a skin-tone-capable emoji opens the global skin-tone picker.
	app.Press("id:emoji-cat-tab-people")
	app.Settle()
	app.LongPress(`id:composer-emoji-panel >> role:button >> text:"👋" >> nth=0`)
	app.Settle()
	app.Find("id:emoji-skin-tone-popover")
	app.Press(`id:emoji-skin-tone-popover >> role:radio >> nth=3`)
	app.Settle()
	if got := a.prefsStore.Get().EmojiSkinTone; got != int(base.SkinToneMedium) {
		t.Fatalf("persisted EmojiSkinTone = %d, want %d", got, base.SkinToneMedium)
	}
	if got := a.composer.text.Get(); got != "👋🏽" {
		t.Fatalf("draft = %q after skin tone pick, want 👋🏽", got)
	}

	// Category-bar skin-tone swatch button opens the global skin-tone picker too
	// (updating the global tone without inserting an emoji).
	app.Press("id:emoji-picker-skin-tone-button")
	app.Settle()
	app.Find("id:emoji-skin-tone-popover")
	app.Press(`id:emoji-skin-tone-popover >> role:radio >> nth=1`)
	app.Settle()
	if got := a.prefsStore.Get().EmojiSkinTone; got != int(base.SkinToneLight) {
		t.Fatalf("persisted EmojiSkinTone after swatch button = %d, want %d", got, base.SkinToneLight)
	}
	if got := a.composer.text.Get(); got != "👋🏽" {
		t.Fatalf("draft changed after swatch button pick: got %q, want 👋🏽", got)
	}

	// Grabber pill sits between the composer and picker body.
	grabber := app.Find("id:composer-emoji-panel-grabber").WindowFrame()
	if grabber.Origin.Y < composerCardBottom(t, app) {
		t.Fatalf("grabber top %v above composer bottom %v", grabber.Origin.Y, composerCardBottom(t, app))
	}
	timelineH := app.Find("id:chat-timeline-scroll").Frame.Size.Height
	app.Press("id:composer-emoji-panel-grabber")
	app.Advance(time.Second)
	app.Settle()
	expandedH := visibleEmojiPanelHeight(t, app, safeBottomY)
	if got := app.Find("id:chat-timeline-scroll").Frame.Size.Height; got != timelineH {
		t.Fatalf("expanding the panel resized the timeline: %v -> %v", timelineH, got)
	}
	if top, bottom := app.Find("id:composer-emoji-panel").WindowFrame().Origin.Y, composerCardBottom(t, app); bottom > top {
		t.Fatalf("expanded panel top %v covers the input's bottom %v", top, bottom)
	}
	if expandedH <= collapsedH+150 {
		t.Fatalf("expanded visible height = %v, want significantly taller than %v", expandedH, collapsedH)
	}
	expandedBar := app.Find("id:emoji-picker-bottom-bar").WindowFrame()
	if math.Abs(float64(expandedBar.Origin.Y+expandedBar.Size.Height-844)) > 0.5 {
		t.Fatalf("expanded bottom bar bottom = %v, want 844", expandedBar.Origin.Y+expandedBar.Size.Height)
	}
	if app.Find("id:composer-emoji-panel").Props.PanScrollHandoffUp {
		t.Fatal("expanded panel should disable PanScrollHandoffUp so upward drags scroll the list")
	}

	// Searching while expanded keeps the panel expanded above the keyboard
	// instead of shrinking it back to collapsed search height.
	app.Press("id:emoji-picker-search-button")
	app.Settle()
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Settle()
	if h := app.Find("id:composer-emoji-panel").WindowFrame().Size.Height; h <= emojiPanelSearchH {
		t.Fatalf("expanded search panel height = %v, want > %v", h, emojiPanelSearchH)
	}
	app.Press("id:emoji-picker-search-button")
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Advance(time.Second)
	if got := visibleEmojiPanelHeight(t, app, safeBottomY); math.Abs(float64(got-expandedH)) > 1 {
		t.Fatalf("visible height after closing expanded search = %v, want %v", got, expandedH)
	}

	// Tapping again collapses back to keyboard height.
	app.Press("id:composer-emoji-panel-grabber")
	app.Advance(time.Second)
	app.Settle()
	if got := visibleEmojiPanelHeight(t, app, safeBottomY); math.Abs(float64(got-collapsedH)) > 0.5 {
		t.Fatalf("collapsed visible height after tap = %v, want %v", got, collapsedH)
	}

	// Dragging up on the picker body while collapsed expands the panel.
	body := app.Find("id:composer-emoji-panel-body").WindowFrame()
	f := app.Touch("id:composer-emoji-panel-body", core.Point{X: body.Size.Width / 2, Y: 100})
	f.Move(core.Point{X: body.Size.Width / 2, Y: 80})
	f.Move(core.Point{X: body.Size.Width / 2, Y: -120})
	f.Lift()
	app.Advance(time.Second)
	app.Settle()
	if got := visibleEmojiPanelHeight(t, app, safeBottomY); math.Abs(float64(got-expandedH)) > 1 {
		t.Fatalf("visible height after upward body drag = %v, want %v", got, expandedH)
	}

	// Dragging down on the grabber while expanded collapses back to keyboard height.
	f = app.Touch("id:composer-emoji-panel-grabber", core.Point{X: 195, Y: 6})
	f.Move(core.Point{X: 195, Y: 30})
	f.Move(core.Point{X: 195, Y: 230})
	f.Lift()
	app.Advance(time.Second)
	app.Settle()
	if got := visibleEmojiPanelHeight(t, app, safeBottomY); math.Abs(float64(got-collapsedH)) > 0.5 {
		t.Fatalf("visible height after downward grabber drag = %v, want %v", got, collapsedH)
	}

	// Dragging down past the dismiss threshold from collapsed closes the panel.
	f = app.Touch("id:composer-emoji-panel-grabber", core.Point{X: 195, Y: 6})
	f.Move(core.Point{X: 195, Y: 30})
	f.Move(core.Point{X: 195, Y: 180})
	f.Lift()
	app.Advance(time.Second)
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("downward drag from collapsed did not dismiss the panel")
	}
}

// Closing the panel gives up only its own keyboard floor.
func TestMobileEmojiPanelKeepsOtherKeyboardFloors(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
	a, app := newEmojiPanelTestApp(t, env, 390, 844)
	a.keyboardHeightPortrait = 336
	app.Post(func() { reserveKeyboardFloor(a.rootCx, 80) })
	app.Settle()

	app.Press("id:composer-emoji-button")
	app.Settle()
	if got := a.rootCx.Env().KeyboardFloor(); !near(got, 336) {
		t.Fatalf("keyboard floor with the panel open = %v, want 336", got)
	}
	app.Back()
	app.Settle()
	if got := a.rootCx.Env().KeyboardFloor(); !near(got, 80) {
		t.Fatalf("keyboard floor after closing the panel = %v, want the other reservation's 80", got)
	}
}

func TestDeleteLastDraftToken(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"hi", "h"},
		{"hi 😀", "hi "},
		{"👋🏽", ""},
		{"👨‍👩‍👧‍👦", ""},
		{"🇺🇸", ""},
		{"hello :blobcat: ", "hello "},
		{"hello :blobcat:", "hello "},
	}
	for _, tc := range cases {
		if got := deleteLastDraftToken(tc.in); got != tc.want {
			t.Errorf("deleteLastDraftToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFilterRecentUnicodeEmojisDropsMXCAndUnknownStrings(t *testing.T) {
	got := filterRecentUnicodeEmojis([]string{
		"mxc://example.org/custom1",
		"😀",
		":blobcat:",
		"👋🏽",
		"😀",
		"https://example.org/foo",
		"",
		"not an emoji",
	}, nil)
	if len(got) != 2 || got[0].Emoji != "😀" || got[1].Emoji != "👋🏽" {
		t.Fatalf("filterRecentUnicodeEmojis = %+v, want [😀 👋🏽]", got)
	}
	if empty := filterRecentUnicodeEmojis([]string{"mxc://example.org/only-custom"}, nil); len(empty) != 0 {
		t.Fatalf("filterRecentUnicodeEmojis(mxc only) = %+v, want empty", empty)
	}
}

func TestMobileStickerPickerReopenPreservesLastPack(t *testing.T) {
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US", SafeArea: core.Edges{Top: 47, Bottom: 34}}
	const rid = id.RoomID("!sticker-reopen:example.org")
	makePack := func(name, sk string) state.CustomEmojiPack {
		items := make([]state.CustomEmoji, 16)
		for i := range items {
			items[i] = state.CustomEmoji{
				Shortcode: sk + string(rune('a'+i)),
				URL:       id.ContentURIString("mxc://example.org/" + sk + string(rune('a'+i))),
			}
		}
		return state.CustomEmojiPack{RoomID: rid, StateKey: sk, Name: name, Emojis: items}
	}
	packs := []state.CustomEmojiPack{
		makePack("Pack 1", "pack1"),
		makePack("Pack 2", "pack2"),
		makePack("Pack 3", "pack3"),
		makePack("Pack 4", "pack4"),
	}
	a, app := newMobileFullScreenTestApp(t, env, 390, 844, func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Timelines[rid] = openTestMessages(rid, 3)
	})
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack { return packs }
	a.selectRoom(rid)
	wantKey := pickerPackKey(packs[3])
	a.prefsStore.Save(func(p *config.Preferences) { p.LastPickerTab = "sticker" })
	a.accountPrefs().Save(func(p *config.AccountPreferences) { p.LastStickerPack = wantKey })
	app.Settle()

	for range 4 {
		app.Press("id:composer-emoji-button")
		app.Settle()
		app.Find("id:sticker-picker-list")
		if got := a.accountPrefs().Get().LastStickerPack; got != wantKey {
			t.Fatalf("LastStickerPack drifted to %q on reopen, want %q", got, wantKey)
		}
		app.Back()
		app.Settle()
	}
}
