// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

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
			// Until the keyboard is down the panel stays folded.
			if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
				t.Fatalf("input bottom while the keyboard goes = %v, want %v", got, withKeyboard)
			}
			env.KeyboardHeight = 0
			app.SetEnvironment(env)
			app.Settle()

			panel := app.Find("id:composer-emoji-panel").WindowFrame()
			if panel.Origin.X != 0 || panel.Size.Width != 390 {
				t.Fatalf("panel frame = %+v, want the window's full width", panel)
			}
			if bottom := panel.Origin.Y + panel.Size.Height; bottom > 844-34 {
				t.Fatalf("panel bottom = %v, want above the bottom safe area", bottom)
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
			env.KeyboardHeight = 336
			app.SetEnvironment(env)
			app.Settle()
			if len(app.Query("id:composer-emoji-panel")) != 0 {
				t.Fatal("panel stayed open under the keyboard")
			}
			if got := composerCardBottom(t, app); math.Abs(float64(got-withKeyboard)) > 0.5 {
				t.Fatalf("input bottom after the swap back = %v, want %v", got, withKeyboard)
			}
			app.Find("label:Emojis & stickers")
		})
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
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("tapping the input left the panel open")
	}
	env.KeyboardHeight = 0
	app.SetEnvironment(env)
	app.Settle()

	// Its own search keeps a strip of the panel above the keyboard.
	app.Press("id:composer-emoji-button")
	app.Settle()
	app.Press("id:composer-emoji-panel >> role:textbox")
	env.KeyboardHeight = 300
	app.SetEnvironment(env)
	app.Settle()
	if h := app.Find("id:composer-emoji-panel").WindowFrame().Size.Height; h != emojiPanelSearchH {
		t.Fatalf("panel height while searching = %v, want %v", h, emojiPanelSearchH)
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
	app.Settle()
	if len(app.Query("id:composer-emoji-panel")) != 0 {
		t.Fatal("panel stayed open after the window widened")
	}
}
