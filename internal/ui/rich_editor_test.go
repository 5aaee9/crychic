// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

const (
	composerEditorSel       = "id:composer-editor"
	composerEditorTextbox   = "id:composer-editor >> role:textbox"
	threadComposerEditorSel = "id:thread-composer-editor"
)

func composerInputFocused(app *nsgotest.App) bool {
	return app.Find(composerEditorTextbox).Focused
}

func newRichEditorTestApp(t *testing.T, profile mxrich.Profile, initial string, onSubmit func()) (*App, *nsgotest.App, *core.Signal[string], *richEditorHandle) {
	t.Helper()
	st := state.NewStore()
	rid := id.RoomID("!rich:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "RichRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)

	var val *core.Signal[string]
	handle := newRichEditorHandle()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		textview.Provide(cx, a.richTextPlugins()...)
		val = core.NewSignal(cx, initial)
		return core.View{
			Style: core.Style{Width: core.Pt(600), Height: core.Pt(400), Padding: core.All(16)},
			Children: []core.Node{
				a.richEditor(cx, richEditorOptions{
					Profile:         profile,
					TestID:          "test-rich-editor",
					Handle:          handle,
					RoomID:          func() id.RoomID { return rid },
					Value:           val.Get,
					OnChange:        val.Set,
					PlaceholderFunc: func() string { return "Write something..." },
					EnterSends:      func() bool { return onSubmit != nil },
					OnSubmit:        onSubmit,
				}),
			},
		}
	}, nsgotest.Size(700, 460), nsgotest.Environment(core.Environment{Locale: "en-US", HardwareKeyboard: true}))
	app.Settle()
	return a, app, val, handle
}

func TestRichEditorTypingFormattingAndNewlines(t *testing.T) {
	_, app, val, handle := newRichEditorTestApp(t, mxrich.ProfileCompact, "", nil)

	app.Type("id:test-rich-editor", "Line 1")
	app.Key("enter")
	app.Type("id:test-rich-editor", "Line 2")
	app.Settle()
	if got := val.Get(); got != "Line 1\nLine 2" {
		t.Fatalf("single Enter markdown = %q, want %q", got, "Line 1\nLine 2")
	}

	// Double Enter splits into a new paragraph.
	app.Key("enter")
	app.Key("enter")
	app.Type("id:test-rich-editor", "Para 2")
	app.Settle()
	if got := val.Get(); got != "Line 1\nLine 2\n\nPara 2" {
		t.Fatalf("double Enter markdown = %q, want %q", got, "Line 1\nLine 2\n\nPara 2")
	}

	// Select all, apply Bold + Spoiler via shortcuts, then Clear Formatting.
	app.Key("mod+a")
	app.Key("mod+b")
	app.Settle()
	if got := val.Get(); !strings.Contains(got, "**Line 1") {
		t.Fatalf("after Mod+B, markdown = %q", got)
	}

	app.Key("mod+shift+p")
	app.Settle()
	if !handle.Session().IsActive(mxrich.MarkSpoiler, nil) {
		t.Fatalf("expected spoiler mark active after Mod+Shift+P")
	}

	app.Key("mod+shift+n")
	app.Settle()
	if got := val.Get(); strings.Contains(got, "**") || strings.Contains(got, "||") {
		t.Fatalf("after Mod+Shift+N clear formatting, markdown = %q", got)
	}
}

func TestRichEditorLiveFormulasAndMermaidDiagram(t *testing.T) {
	_, app, val, _ := newRichEditorTestApp(t, mxrich.ProfileMessage, "", nil)

	// Load inline formula + display formula + Mermaid block.
	val.Set("Check $E=mc^2$ and:\n\n$$\n\\frac{a}{b}\n$$\n\n```mermaid\ngraph TD\n  A --> B\n```")
	app.Settle()

	if n := len(app.Query("id:rich-editor-math-inline")); n != 1 {
		t.Fatalf("expected 1 inline math node view, got %d", n)
	}
	if n := len(app.Query("id:rich-editor-math-block")); n != 1 {
		t.Fatalf("expected 1 block math node view, got %d", n)
	}
	if n := len(app.Query("id:formula")); n != 2 {
		t.Fatalf("expected 2 live formula.View instances, got %d", n)
	}
	if n := len(app.Query("id:diagram")); n != 1 {
		t.Fatalf("expected 1 live Mermaid diagram.View inside codeBlock, got %d", n)
	}

	// Clicking inline formula opens the TeX edit popover and updates the atom.
	app.Press("id:rich-editor-math-inline")
	app.Settle()
	app.Find("id:rich-editor-math-popover")
	app.Clear("id:rich-editor-math-input")
	app.Type("id:rich-editor-math-input", "a^2+b^2=c^2")
	app.Press("label:Apply")
	app.Settle()

	if got := val.Get(); !strings.Contains(got, "$a^2+b^2=c^2$") {
		t.Fatalf("after formula popover edit, markdown = %q", got)
	}
}

func TestRichEditorBubbleMenuLinkValidationAndContextMenu(t *testing.T) {
	_, app, val, handle := newRichEditorTestApp(t, mxrich.ProfileMessage, "hello world", nil)

	// Select "world" programmatically via Session and verify BubbleMenu appears.
	sess := handle.Session()
	doc := sess.State().Doc
	tr := sess.State().Tr().SetSelection(richeditor.TextSelectionAt(doc, 7, 12))
	sess.Dispatch(tr)
	app.Settle()

	app.Find("id:rich-editor-bubble-toolbar")
	app.Press("id:rich-editor-bubble-toolbar >> label:Bold")
	app.Settle()
	if got := val.Get(); got != "hello **world**" {
		t.Fatalf("after BubbleMenu Bold, markdown = %q, want %q", got, "hello **world**")
	}

	// Open Link popover, reject javascript: URL, then apply valid https URL.
	app.Press("id:rich-editor-bubble-toolbar >> label:Create Link")
	app.Settle()
	app.Find("id:rich-editor-link-popover")
	app.Type("id:rich-editor-link-input", "javascript:alert(1)")
	app.Press("label:Apply")
	app.Settle()
	if !app.Exists("id:rich-editor-link-popover") {
		t.Fatal("link popover closed for unsafe javascript: URL")
	}

	app.Clear("id:rich-editor-link-input")
	app.Type("id:rich-editor-link-input", "https://example.org/docs")
	app.Press("label:Apply")
	app.Settle()
	if app.Exists("id:rich-editor-link-popover") {
		t.Fatal("link popover did not close after valid URL")
	}
	if got := val.Get(); !strings.Contains(got, "(https://example.org/docs)") {
		t.Fatalf("after applying link, markdown = %q", got)
	}

	// Desktop right-click context menu shows Formatting submenu and standard actions.
	app.RightClick("id:test-rich-editor")
	app.Settle()
	for _, label := range []string{"Undo", "Redo", "Cut", "Copy", "Paste", "Delete", "Formatting", "Select All"} {
		if !app.Exists("label:" + label) {
			t.Fatalf("expected %q in rich editor context menu", label)
		}
	}
}
func TestRichEditorInputRulesSlashGuardAndRichEditRoundTrip(t *testing.T) {
	_, app, val, handle := newRichEditorTestApp(t, mxrich.ProfileMessage, "", nil)

	// Live input rules convert $E=mc^2$ into a live formula.View and ||secret|| into a spoiler mark.
	app.Type("id:test-rich-editor", "$E=mc^2$ ||secret||")
	app.Settle()
	if len(app.Query("id:rich-editor-math-inline")) != 1 {
		t.Fatalf("expected inline math atom after typing $E=mc^2$, got markdown %q", val.Get())
	}
	if len(app.Query("id:formula")) != 1 {
		t.Fatalf("expected live formula.View after typing $E=mc^2$")
	}
	if got := val.Get(); got != "$E=mc^2$ ||secret||" {
		t.Fatalf("round-trip markdown after live input rules = %q, want %q", got, "$E=mc^2$ ||secret||")
	}

	// Slash commands must not trigger bold/formula input rules.
	val.Set("")
	app.Settle()
	app.Type("id:test-rich-editor", "/me **literal** $x$")
	app.Settle()
	if len(app.Query("id:rich-editor-math-inline")) != 0 {
		t.Fatal("slash command triggered formula input rule")
	}
	if got := handle.Session().State().Doc.TextContent(); got != "/me **literal** $x$" {
		t.Fatalf("slash command doc text = %q, want literal syntax", got)
	}

	// Loading Matrix HTML (as message edit does) hydrates rich nodes and marks.
	const mxHTML = `<p>Hi <a href="https://matrix.to/#/@alice:example.org">Alice</a>, <strong>bold</strong> <span data-mx-spoiler="hint">hidden</span> <span data-mx-maths="x^2"><code>x^2</code></span></p>`
	md := handle.SetMatrixHTML("fallback", mxHTML)
	val.Set(md)
	app.Settle()
	if len(app.Query("id:rich-editor-mention")) != 1 {
		t.Fatalf("expected hydrated mention pill in rich editor, markdown=%q", md)
	}
	if len(app.Query("id:rich-editor-math-inline")) != 1 {
		t.Fatalf("expected hydrated inline math in rich editor, markdown=%q", md)
	}
	if !strings.Contains(md, "**bold**") || !strings.Contains(md, "||hint|hidden||") || !strings.Contains(md, "$x^2$") || !strings.Contains(md, "@alice:example.org") {
		t.Fatalf("hydrated Matrix HTML markdown = %q", md)
	}
}
