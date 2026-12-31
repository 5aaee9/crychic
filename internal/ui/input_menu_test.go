// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestComposerInputContextMenu(t *testing.T) {
	rid := id.RoomID("!inputmenu:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "MenuRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Settle()

	app.Type(composerEditorSel, "hello world")
	for range len("world") {
		app.Key("shift+left")
	}
	app.Settle()

	// Formatting shortcuts apply to the current selection ("world").
	app.Key("mod+b")
	app.Key("mod+i")
	app.Settle()

	if got := a.composer.markdown(); got != "hello ***world***" {
		t.Fatalf("after mod+b / mod+i shortcuts, value = %q, want %q", got, "hello ***world***")
	}

	// Cut & Paste through the custom Libadwaita menu (without a Formatting submenu).
	app.Key("home")
	for range len("hello") {
		app.Key("shift+right")
	}
	app.RightClick(composerEditorSel)
	app.Settle()

	for _, label := range []string{"Undo", "Redo", "Cut", "Copy", "Paste", "Delete", "Select All"} {
		if !app.Exists("label:" + label) {
			t.Fatalf("expected %q menuitem in composer context menu", label)
		}
	}
	if app.Exists("label:Formatting") {
		t.Fatal("did not expect Formatting submenu in composer context menu")
	}

	app.Press("label:Cut")
	app.Settle()
	if got := a.composer.markdown(); got != " ***world***" {
		t.Fatalf("after Cut from menu, value = %q, want %q", got, " ***world***")
	}

	app.RightClick(composerEditorSel)
	app.Settle()
	app.Press("label:Paste")
	app.Settle()
	if got := a.composer.markdown(); got != "hello ***world***" {
		t.Fatalf("after Paste from menu, value = %q, want %q", got, "hello ***world***")
	}
}

func startPlainInputMenu(t *testing.T, env core.Environment, testID string) *nsgotest.App {
	t.Helper()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		val := core.NewSignal(cx, "hello")
		ref := new(core.Ref)
		return core.View{Children: []core.Node{
			a.adwTextInputMenu(cx, textInputMenuOptions{
				Ref: ref, Style: core.Style{Width: core.Pt(240)},
			}, core.Input{
				Ref:      ref,
				TestID:   testID,
				Value:    val.Get,
				OnChange: val.Set,
				Style:    core.Style{Height: core.Pt(32)},
			}),
		}}
	}, nsgotest.Size(400, 300), nsgotest.Environment(env))
	app.Settle()
	return app
}

func TestPlainTextInputContextMenuOmitsFormatting(t *testing.T) {
	for _, env := range []core.Environment{{OS: core.OSLinux}, {OS: core.OSMacOS, Simulated: true}, {OS: core.OSWindows, Simulated: true}} {
		t.Run(string(env.OS), func(t *testing.T) {
			app := startPlainInputMenu(t, env, "plain-input")
			app.RightClick("id:plain-input")
			app.Settle()
			if !app.Exists("label:Paste") || !app.Exists("label:Select All") {
				t.Fatal("expected standard edit actions in plain text input menu")
			}
			if app.Exists("label:Formatting") {
				t.Fatal("plain text input menu should not include Formatting submenu")
			}
		})
	}
}

func checkNativeInputMenu(t *testing.T, env core.Environment, testID string) {
	t.Helper()
	if nsgotest.Target() != "" {
		t.Skip("checks headless platform input handlers")
	}
	app := startPlainInputMenu(t, env, testID)
	input := app.Find("id:" + testID)
	if got := input.Bounds().Size.Width; got != 240 {
		t.Fatalf("input width = %v, want 240", got)
	}
	for v := input; v != nil; v = v.Parent {
		if v.Events.Has(nsgotest.EventContextMenu) {
			t.Fatal("custom menu intercepts native input editing")
		}
	}
	app.Focus("id:" + testID)
	app.Key("Backspace")
	if got := app.Find("id:" + testID).Text; got != "hell" {
		t.Fatalf("after backspace = %q, want hell", got)
	}
}

func TestMobileInputContextMenuStaysNative(t *testing.T) {
	for _, os := range []core.OS{core.OSAndroid, core.OSIOS} {
		t.Run(string(os), func(t *testing.T) {
			checkNativeInputMenu(t, core.Environment{OS: os, Idiom: core.IdiomPhone}, "mobile-input")
		})
	}
}

func TestDesktopInputContextMenuStaysNative(t *testing.T) {
	for _, os := range []core.OS{core.OSMacOS, core.OSWindows} {
		t.Run(string(os), func(t *testing.T) {
			checkNativeInputMenu(t, core.Environment{OS: os, Idiom: core.IdiomDesktop}, "plain-input")
		})
	}
}
