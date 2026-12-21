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

func TestMarkdownFormatHelpers(t *testing.T) {
	tests := []struct {
		name      string
		kind      markdownFormatKind
		text      string
		sel       core.TextRange
		wantRep   string
		wantStart int
		wantEnd   int
		wantOK    bool
	}{
		{
			name:      "bold empty inserts markers with caret inside",
			kind:      mdFormatBold,
			text:      "hello ",
			sel:       core.TextRange{Start: 6, End: 6},
			wantRep:   "****",
			wantStart: 8,
			wantEnd:   8,
			wantOK:    true,
		},
		{
			name:      "bold wraps selection",
			kind:      mdFormatBold,
			text:      "hello world",
			sel:       core.TextRange{Start: 6, End: 11},
			wantRep:   "**world**",
			wantStart: 8,
			wantEnd:   13,
			wantOK:    true,
		},
		{
			name:      "bold unwraps already wrapped selection",
			kind:      mdFormatBold,
			text:      "hello **world**",
			sel:       core.TextRange{Start: 6, End: 15},
			wantRep:   "world",
			wantStart: 6,
			wantEnd:   11,
			wantOK:    true,
		},
		{
			name:      "italic wraps selection",
			kind:      mdFormatItalic,
			text:      "hello world",
			sel:       core.TextRange{Start: 0, End: 5},
			wantRep:   "*hello*",
			wantStart: 1,
			wantEnd:   6,
			wantOK:    true,
		},
		{
			name:      "strikethrough wraps selection",
			kind:      mdFormatStrike,
			text:      "old",
			sel:       core.TextRange{Start: 0, End: 3},
			wantRep:   "~~old~~",
			wantStart: 2,
			wantEnd:   5,
			wantOK:    true,
		},
		{
			name:      "spoiler wraps selection",
			kind:      mdFormatSpoiler,
			text:      "secret",
			sel:       core.TextRange{Start: 0, End: 6},
			wantRep:   "||secret||",
			wantStart: 2,
			wantEnd:   8,
			wantOK:    true,
		},
		{
			name:      "quote empty inserts prefix",
			kind:      mdFormatQuote,
			text:      "",
			sel:       core.TextRange{Start: 0, End: 0},
			wantRep:   "> ",
			wantStart: 2,
			wantEnd:   2,
			wantOK:    true,
		},
		{
			name:      "quote multiline prefixes every line",
			kind:      mdFormatQuote,
			text:      "line1\nline2",
			sel:       core.TextRange{Start: 0, End: 11},
			wantRep:   "> line1\n> line2",
			wantStart: 0,
			wantEnd:   15,
			wantOK:    true,
		},
		{
			name:      "quote toggles off when all non-empty lines quoted",
			kind:      mdFormatQuote,
			text:      "> line1\n> line2",
			sel:       core.TextRange{Start: 0, End: 15},
			wantRep:   "line1\nline2",
			wantStart: 0,
			wantEnd:   11,
			wantOK:    true,
		},
		{
			name:      "monospace inline wraps with single backticks",
			kind:      mdFormatMonospace,
			text:      "foo",
			sel:       core.TextRange{Start: 0, End: 3},
			wantRep:   "`foo`",
			wantStart: 1,
			wantEnd:   4,
			wantOK:    true,
		},
		{
			name:      "monospace multiline wraps with code fence",
			kind:      mdFormatMonospace,
			text:      "a\nb",
			sel:       core.TextRange{Start: 0, End: 3},
			wantRep:   "```\na\nb\n```",
			wantStart: 4,
			wantEnd:   7,
			wantOK:    true,
		},
		{
			name:      "link empty places caret in brackets",
			kind:      mdFormatLink,
			text:      "",
			sel:       core.TextRange{Start: 0, End: 0},
			wantRep:   "[](url)",
			wantStart: 1,
			wantEnd:   1,
			wantOK:    true,
		},
		{
			name:      "link plain text selects url placeholder",
			kind:      mdFormatLink,
			text:      "click",
			sel:       core.TextRange{Start: 0, End: 5},
			wantRep:   "[click](url)",
			wantStart: 8,
			wantEnd:   11,
			wantOK:    true,
		},
		{
			name:      "link url selects text placeholder",
			kind:      mdFormatLink,
			text:      "https://example.com",
			sel:       core.TextRange{Start: 0, End: 19},
			wantRep:   "[text](https://example.com)",
			wantStart: 1,
			wantEnd:   5,
			wantOK:    true,
		},
		{
			name:      "clear strips nested markdown",
			kind:      mdFormatClear,
			text:      "> **~~[hi](https://a.b)~~**",
			sel:       core.TextRange{Start: 0, End: 27},
			wantRep:   "hi",
			wantStart: 0,
			wantEnd:   2,
			wantOK:    true,
		},
		{
			name:      "clear returns false on plain text",
			kind:      mdFormatClear,
			text:      "plain",
			sel:       core.TextRange{Start: 0, End: 5},
			wantRep:   "",
			wantStart: 0,
			wantEnd:   5,
			wantOK:    false,
		},
		{
			name:      "clear returns false on empty selection",
			kind:      mdFormatClear,
			text:      "**bold**",
			sel:       core.TextRange{Start: 2, End: 2},
			wantRep:   "",
			wantStart: 2,
			wantEnd:   2,
			wantOK:    false,
		},
		{
			name:      "utf16 offsets handle astral emoji",
			kind:      mdFormatBold,
			text:      "😀 hi",
			sel:       core.TextRange{Start: 3, End: 5},
			wantRep:   "**hi**",
			wantStart: 5,
			wantEnd:   7,
			wantOK:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rep, s, e, ok := applyMarkdownFormat(tc.kind, tc.text, tc.sel)
			if ok != tc.wantOK || rep != tc.wantRep || s != tc.wantStart || e != tc.wantEnd {
				t.Fatalf("applyMarkdownFormat(%v, %q, %+v) = (%q, %d, %d, %v), want (%q, %d, %d, %v)",
					tc.kind, tc.text, tc.sel, rep, s, e, ok, tc.wantRep, tc.wantStart, tc.wantEnd, tc.wantOK)
			}
		})
	}
}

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

	inputSel := "id:chat-composer >> role:textbox"
	app.Type(inputSel, "hello world")
	app.Select(inputSel, 6, 11)

	// Right-click opens our custom Libadwaita menu with Formatting submenu.
	app.RightClick(inputSel)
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

	if got := app.Find(inputSel).Text; got != "hello **world**" {
		t.Fatalf("after Bold from menu, value = %q, want %q", got, "hello **world**")
	}

	// Keyboard shortcut applies Italic to the current selection ("world").
	app.Key("ctrl+i")
	app.Settle()

	if got := app.Find(inputSel).Text; got != "hello ***world***" {
		t.Fatalf("after ctrl+i shortcut, value = %q, want %q", got, "hello ***world***")
	}

	// Cut & Paste through the custom menu.
	app.Select(inputSel, 0, 5)
	app.RightClick(inputSel)
	app.Settle()
	app.Press("label:Cut")
	app.Settle()
	if got := app.Find(inputSel).Text; got != " ***world***" {
		t.Fatalf("after Cut from menu, value = %q, want %q", got, " ***world***")
	}

	app.RightClick(inputSel)
	app.Settle()
	app.Press("label:Paste")
	app.Settle()
	if got := app.Find(inputSel).Text; got != "hello ***world***" {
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
					Ref:      ref,
					Value:    val.GetUntracked,
					Markdown: true,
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
