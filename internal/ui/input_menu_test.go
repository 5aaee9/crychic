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

	// Right-click opens our custom Libadwaita menu with Formatting submenu.
	app.RightClick(composerEditorSel)
	app.Settle()

	for _, label := range []string{"Undo", "Redo", "Cut", "Copy", "Paste", "Delete", "Formatting", "Select All"} {
		if !app.Exists("label:" + label) {
			t.Fatalf("expected %q menuitem in composer context menu", label)
		}
	}

	// Open Formatting submenu and click Bold.
	app.Hover("label:Formatting")
	app.Settle()
	app.Press("label:Bold")
	app.Settle()

	if got := a.composer.text.Get(); got != "hello **world**" {
		t.Fatalf("after Bold from menu, value = %q, want %q", got, "hello **world**")
	}

	// Keyboard shortcut applies Italic to the current selection ("world").
	app.Key("mod+i")
	app.Settle()

	if got := a.composer.text.Get(); got != "hello ***world***" {
		t.Fatalf("after mod+i shortcut, value = %q, want %q", got, "hello ***world***")
	}

	// Cut & Paste through the custom menu.
	app.Key("home")
	for range len("hello") {
		app.Key("shift+right")
	}
	app.RightClick(composerEditorSel)
	app.Settle()
	app.Press("label:Cut")
	app.Settle()
	if got := a.composer.text.Get(); got != " ***world***" {
		t.Fatalf("after Cut from menu, value = %q, want %q", got, " ***world***")
	}

	app.RightClick(composerEditorSel)
	app.Settle()
	app.Press("label:Paste")
	app.Settle()
	if got := a.composer.text.Get(); got != "hello ***world***" {
		t.Fatalf("after Paste from menu, value = %q, want %q", got, "hello ***world***")
	}
}

func TestPlainTextInputContextMenuOmitsFormatting(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		val := core.NewSignal(cx, "hello")
		ref := new(core.Ref)
		return core.View{
			Style: core.Style{Width: core.Pt(300), Padding: core.All(12)},
			Children: []core.Node{
				a.adwTextInputMenu(cx, textInputMenuOptions{
					Ref: ref,
				}, core.Input{
					Ref:      ref,
					TestID:   "plain-input",
					Value:    val.Get,
					OnChange: val.Set,
					Style:    core.Style{Height: core.Pt(32)},
				}),
			},
		}
	}, nsgotest.Size(400, 300))
	app.Settle()

	app.RightClick("id:plain-input")
	app.Settle()

	if !app.Exists("label:Paste") || !app.Exists("label:Select All") {
		t.Fatal("expected standard edit actions in plain text input menu")
	}
	if app.Exists("label:Formatting") {
		t.Fatal("plain text input menu should not include Formatting submenu")
	}
}

func TestMobileInputContextMenuStaysNative(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), state.NewStore())

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		val := core.NewSignal(cx, "hello")
		ref := new(core.Ref)
		return core.View{
			Style: core.Style{Width: core.Pt(300), Padding: core.All(12)},
			Children: []core.Node{
				a.adwTextInputMenu(cx, textInputMenuOptions{
					Ref: ref,
				}, core.Input{
					Ref:      ref,
					TestID:   "mobile-input",
					Value:    val.Get,
					OnChange: val.Set,
					Style:    core.Style{Height: core.Pt(32)},
				}),
			},
		}
	}, nsgotest.Size(390, 600), nsgotest.Environment(core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone}))
	app.Settle()

	if app.Find("id:mobile-input").Events.Has(nsgotest.EventContextMenu) {
		t.Fatal("expected mobile input to leave context menu to native touch edit bar")
	}
}
