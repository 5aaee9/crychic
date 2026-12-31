// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func checkComposerButtonRow(t *testing.T, app *nsgotest.App, size core.Points, selectors ...string) {
	t.Helper()
	card := app.Find("id:chat-composer").Children[0].WindowFrame()
	right := card.Origin.X
	var top core.Points
	for i, sel := range selectors {
		f := app.Find(sel).WindowFrame()
		if !near(f.Size.Width, size) || !near(f.Size.Height, size) {
			t.Fatalf("%s frame %+v, want a %v square", sel, f, size)
		}
		if i == 0 {
			top = f.Origin.Y
		}
		if !near(f.Origin.Y, top) || f.Origin.X < right-0.5 || f.Origin.Y < card.Origin.Y ||
			f.Origin.X+f.Size.Width > card.Origin.X+card.Size.Width || f.Origin.Y+f.Size.Height > card.Origin.Y+card.Size.Height {
			t.Fatalf("%s frame %+v outside row at y=%v after x=%v in card %+v", sel, f, top, right, card)
		}
		right = f.Origin.X + f.Size.Width
	}
}

func TestComposerButtonFrames(t *testing.T) {
	for _, tc := range []struct {
		name          string
		os            core.OS
		width, target core.Points
		zoom, text    int
		stacked       bool
	}{
		{"ios", core.OSIOS, 390, 44, 100, 100, false},
		{"android-narrow", core.OSAndroid, 320, 48, 100, 100, false},
		{"android-large-text", core.OSAndroid, 320, 48, 100, 150, true},
		{"android-zoom", core.OSAndroid, 320, 48, 150, 150, true},
		{"ios-zoom", core.OSIOS, 390, 52.8, 150, 150, true},
		{"desktop", core.OSLinux, 1024, 32, 100, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetUIScale(t)
			env := core.Environment{OS: tc.os, Idiom: core.IdiomPhone, Locale: "en-US"}
			if tc.os == core.OSLinux {
				env.Idiom = core.IdiomDesktop
			}
			const room id.RoomID = "!composer:example.org"
			st := loggedInStoreForI18nTest()
			st.WithLock(func(s *state.Store) {
				s.Rooms[room] = &state.Room{ID: room, Name: "Lobby", HistoryStart: state.HistoryReached}
				s.Timelines[room] = openTestMessages(room, 3)
			})
			prefs := config.DefaultPreferences()
			prefs.InterfaceScale, prefs.ChatTextScale = tc.zoom, tc.text
			prefs.Translation.Enabled = true
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(tc.width, 844), nsgotest.Environment(env), nsgotest.MicrophoneInput(&nsgotest.Microphone{}))
			a.selectRoom(room)
			app.Settle()

			checkBar := func(last string) {
				t.Helper()
				checkComposerButtonRow(t, app, tc.target, "id:composer-add", "id:composer-translate-button", "id:composer-emoji-button", last)
				input := app.Find(composerEditorSel).WindowFrame()
				attach := app.Find("id:composer-add").WindowFrame()
				translate := app.Find("id:composer-translate-button").WindowFrame()
				stacked := input.Origin.Y+input.Size.Height <= attach.Origin.Y+0.5
				if stacked != tc.stacked || input.Size.Width < 80 || (!stacked &&
					(input.Origin.X < attach.Origin.X+attach.Size.Width-0.5 || input.Origin.X+input.Size.Width > translate.Origin.X+0.5)) {
					t.Fatalf("want stacked=%v, got input %+v between %+v and %+v", tc.stacked, input, attach, translate)
				}
			}
			checkBar("id:composer-voice-record")
			field := app.Find(composerEditorSel).ID
			app.Type(composerEditorSel, "hi")
			if tc.os == core.OSLinux {
				a.fileDragOver.Set(true)
			} else {
				env.KeyboardHeight = 280
				app.SetEnvironment(env)
			}
			app.Settle()
			checkBar("label:Send message")
			if app.Find(composerEditorSel).ID != field || !composerInputFocused(app) || a.composer.markdownUntracked() != "hi" {
				t.Fatal("the editor lost its mount, focus or draft")
			}
			if tc.os == core.OSLinux {
				app.Find("id:composer-drop-zone")
				a.fileDragOver.Set(false)
			} else {
				card := app.Find("id:chat-composer").Children[0].WindowFrame()
				if gap := 844 - env.KeyboardHeight - card.Origin.Y - card.Size.Height; !near(gap, uiPt(composerKeyboardGap)) {
					t.Fatalf("keyboard gap = %v, want %v", gap, uiPt(composerKeyboardGap))
				}
			}

			if tc.os != core.OSLinux {
				a.composer.translationOriginal.Set(a.composer.draft.Get())
				a.composer.setText("hello")
				app.Settle()
				restore := app.Find("id:composer-translate-restore").WindowFrame()
				closeButton := app.Find("id:composer-translate-dismiss").WindowFrame()
				minHeight := touchTargetSize(a.rootCx, 0)
				if restore.Size.Height < minHeight || closeButton.Size.Height < minHeight || closeButton.Size.Width < minHeight ||
					restore.Origin.X+restore.Size.Width > closeButton.Origin.X || closeButton.Origin.X+closeButton.Size.Width > tc.width {
					t.Fatalf("translation actions: restore=%v dismiss=%v", restore, closeButton)
				}
				app.Touch("id:composer-translate-dismiss", core.Point{X: 2, Y: 2}).Lift()
				app.Settle()
				if app.Exists("id:composer-translation-banner") || a.composer.markdown() != "hello" {
					t.Fatal("dismissing the translation must leave the current draft")
				}
			}

			a.composer.setText("")
			a.composer.setVoice(voiceView{phase: voiceRecording, elapsed: 12 * time.Minute})
			app.Advance(time.Second)
			checkComposerButtonRow(t, app, tc.target, "id:composer-voice-discard", "id:composer-voice-stop", "id:composer-voice-send")
			if tc.os != core.OSLinux {
				app.Touch("id:composer-voice-discard", core.Point{X: 2, Y: tc.target / 2}).Lift()
				app.Settle()
				if app.Exists("id:composer-voice") {
					t.Fatal("touching the outer edge of discard left the recording open")
				}
			}
		})
	}
}

func TestComposerTouchStackKeepsSelection(t *testing.T) {
	resetUIScale(t)
	env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := newEmojiPanelTestApp(t, env, 320, 720)
	a.setChatTextScale(150)
	app.Type(composerEditorSel, "hello")
	app.Key("shift+left")
	app.Settle()
	selection := a.composer.editor.Session().State().Selection
	if selection.To()-selection.From() != 1 {
		t.Fatal("expected one selected character")
	}
	field := app.Find(composerEditorSel).ID
	for _, enabled := range []bool{true, false} {
		a.translationPrefs.Set(config.TranslationPrefs{Enabled: enabled})
		app.Settle()
		input := app.Find(composerEditorSel)
		box, emoji := input.WindowFrame(), app.Find("id:composer-emoji-button").WindowFrame()
		if stacked := box.Origin.Y+box.Size.Height <= emoji.Origin.Y+0.5; stacked != enabled {
			t.Fatalf("translation=%v, input %+v, emoji %+v", enabled, box, emoji)
		}
		if input.ID != field || !composerInputFocused(app) || a.composer.markdownUntracked() != "hello" || !a.composer.editor.Session().State().Selection.Eq(selection) {
			t.Fatalf("translation=%v changed editor identity, focus, draft or selection", enabled)
		}
	}
}
