// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/richeditor"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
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

func newRichEditorTestApp(t *testing.T, profile mxrich.Profile, initial string, onSubmit func()) (*App, *nsgotest.App, *core.Signal[mxrich.Draft], *richEditorHandle) {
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

	var val *core.Signal[mxrich.Draft]
	handle := newRichEditorHandle()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		textview.Provide(cx, a.richTextPlugins()...)
		val = core.NewSignal(cx, mxrich.MarkdownDraft(initial))
		return core.View{
			Style: core.Style{Width: core.Pt(600), Height: core.Pt(400), Padding: core.All(16)},
			Children: []core.Node{
				a.richEditor(cx, richEditorOptions{
					Profile:         profile,
					TestID:          "test-rich-editor",
					Handle:          handle,
					RoomID:          func() id.RoomID { return rid },
					Draft:           val.Get,
					OnDraftChange:   val.Set,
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
	if got := val.Get().MarkdownText(); got != "Line 1\nLine 2" {
		t.Fatalf("single Enter markdown = %q, want %q", got, "Line 1\nLine 2")
	}

	// Double Enter splits into a new paragraph.
	app.Key("enter")
	app.Key("enter")
	app.Type("id:test-rich-editor", "Para 2")
	app.Settle()
	if got := val.Get().MarkdownText(); got != "Line 1\nLine 2\n\nPara 2" {
		t.Fatalf("double Enter markdown = %q, want %q", got, "Line 1\nLine 2\n\nPara 2")
	}

	// Select all, apply Bold + Spoiler via shortcuts, then Clear Formatting.
	app.Key("mod+a")
	app.Key("mod+b")
	app.Settle()
	if got := val.Get().MarkdownText(); !strings.Contains(got, "**Line 1") {
		t.Fatalf("after Mod+B, markdown = %q", got)
	}

	app.Key("mod+shift+p")
	app.Settle()
	if !handle.Session().IsActive(mxrich.MarkSpoiler, nil) {
		t.Fatalf("expected spoiler mark active after Mod+Shift+P")
	}

	app.Key("mod+shift+n")
	app.Settle()
	if got := val.Get().MarkdownText(); strings.Contains(got, "**") || strings.Contains(got, "||") {
		t.Fatalf("after Mod+Shift+N clear formatting, markdown = %q", got)
	}
}

func TestRichEditorLiveFormulasAndMermaidDiagram(t *testing.T) {
	_, app, val, _ := newRichEditorTestApp(t, mxrich.ProfileMessage, "", nil)

	// Load inline formula + display formula + Mermaid block.
	val.Set(mxrich.MarkdownDraft("Check $E=mc^2$ and:\n\n$$\n\\frac{a}{b}\n$$\n\n```mermaid\ngraph TD\n  A --> B\n```"))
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

	if got := val.Get().MarkdownText(); !strings.Contains(got, "$a^2+b^2=c^2$") {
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
	if got := val.Get().MarkdownText(); got != "hello **world**" {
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
	if got := val.Get().MarkdownText(); !strings.Contains(got, "(https://example.org/docs)") {
		t.Fatalf("after applying link, markdown = %q", got)
	}

	// Desktop right-click context menu shows standard edit actions without a Formatting submenu.
	app.RightClick("id:test-rich-editor")
	app.Settle()
	for _, label := range []string{"Undo", "Redo", "Cut", "Copy", "Paste", "Delete", "Select All"} {
		if !app.Exists("label:" + label) {
			t.Fatalf("expected %q in rich editor context menu", label)
		}
	}
	if app.Exists("label:Formatting") {
		t.Fatal("did not expect Formatting submenu in rich editor context menu")
	}
}
func TestRichEditorInputRulesSlashGuardAndRichEditRoundTrip(t *testing.T) {
	_, app, val, handle := newRichEditorTestApp(t, mxrich.ProfileMessage, "", nil)

	// Live input rules convert $E=mc^2$ into a live formula.View and ||secret|| into a spoiler mark.
	app.Type("id:test-rich-editor", "$E=mc^2$ ||secret||")
	app.Settle()
	if len(app.Query("id:rich-editor-math-inline")) != 1 {
		t.Fatalf("expected inline math atom after typing $E=mc^2$, got markdown %q", val.Get().MarkdownText())
	}
	if len(app.Query("id:formula")) != 1 {
		t.Fatalf("expected live formula.View after typing $E=mc^2$")
	}
	if got := val.Get().MarkdownText(); got != "$E=mc^2$ ||secret||" {
		t.Fatalf("round-trip markdown after live input rules = %q, want %q", got, "$E=mc^2$ ||secret||")
	}

	// Slash commands must not trigger bold/formula input rules.
	val.Set(mxrich.Draft{})
	app.Settle()
	app.Type("id:test-rich-editor", "/me **literal** $x$")
	app.Settle()
	if len(app.Query("id:rich-editor-math-inline")) != 0 {
		t.Fatal("slash command triggered formula input rule")
	}
	if got := handle.Session().State().Doc.TextContent(); got != "/me **literal** $x$" {
		t.Fatalf("slash command doc text = %q, want literal syntax", got)
	}

	// Loading Matrix HTML (as message edit does) hydrates rich nodes and marks directly into the AST.
	const mxHTML = `<p>Hi <a href="https://matrix.to/#/@alice:example.org">Alice</a>, <strong>bold</strong> <span data-mx-spoiler="hint">hidden</span> <span data-mx-maths="x^2"><code>x^2</code></span></p>`
	doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), "fallback", mxHTML)
	if err != nil {
		t.Fatalf("DecodeMatrix: %v", err)
	}
	val.Set(mxrich.RichDraft(doc))
	app.Settle()
	md := handle.Markdown()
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

func TestComposerBubbleMenuTapToggleStoredMarksAndModeSwitch(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!composer:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
	})
	prefs := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.Environment(core.Environment{Locale: "en-US", HardwareKeyboard: true}))
	app.Settle()

	// Unfocused composer keeps the BubbleMenu hidden.
	if app.Exists("id:rich-editor-bubble-toolbar") {
		t.Fatal("bubble menu should stay hidden while unfocused")
	}

	// First click focuses the composer without popping the BubbleMenu.
	app.Press(composerEditorTextbox)
	app.Settle()
	if !composerInputFocused(app) {
		t.Fatal("first click should focus composer")
	}
	if app.Exists("id:rich-editor-bubble-toolbar") {
		t.Fatal("bubble menu should stay hidden after initial focus click")
	}
	app.Type(composerEditorSel, "plain ")
	app.Settle()
	if app.Exists("id:rich-editor-bubble-toolbar") {
		t.Fatal("bubble menu should stay hidden while typing")
	}

	// Second click while focused opens the floating BubbleMenu anchored over the caret,
	// clamped horizontally within the composer card so it never overhangs the sidebar.
	app.Press(composerEditorTextbox)
	app.Settle()
	pageX := func(v *nsgotest.View) core.Points {
		var x core.Points
		for cur := v; cur != nil; cur = cur.Parent {
			x += cur.Frame.Origin.X
		}
		return x
	}
	bubble := app.Find("id:rich-editor-bubble-menu")
	composerCard := app.Find("id:chat-composer").Children[0]
	bubbleLeft := pageX(bubble)
	cardLeft := pageX(composerCard)
	if bubbleLeft < cardLeft-1 {
		t.Fatalf("bubble menu left %.1f overhangs composer card left %.1f", bubbleLeft, cardLeft)
	}
	if bubbleLeft+bubble.Frame.Size.Width > cardLeft+composerCard.Frame.Size.Width+1 {
		t.Fatalf("bubble menu right %.1f overhangs composer card right %.1f",
			bubbleLeft+bubble.Frame.Size.Width, cardLeft+composerCard.Frame.Size.Width)
	}
	app.Find("id:rich-editor-bubble-toolbar")
	app.Find("id:composer-mode-toggle")

	// Clicking the focused input again hides it.
	app.Press(composerEditorTextbox)
	app.Settle()
	if app.Exists("id:rich-editor-bubble-toolbar") {
		t.Fatal("second tap while focused should hide bubble menu")
	}

	// Open it again and verify office-style StoredMarks on collapsed caret.
	app.Press(composerEditorTextbox)
	app.Settle()
	app.Press("id:rich-editor-bubble-toolbar >> label:Bold")
	app.Settle()
	if !a.composer.editor.Session().IsActive("bold", nil) {
		t.Fatal("expected bold mark active after clicking Bold on collapsed caret")
	}
	if !composerInputFocused(app) {
		t.Fatal("clicking Bold stole focus from composer")
	}
	app.Type(composerEditorSel, "strong")
	app.Settle()
	app.Press("id:rich-editor-bubble-toolbar >> label:Clear Formatting")
	app.Settle()
	if a.composer.editor.Session().IsActive("bold", nil) {
		t.Fatal("expected Clear Formatting on collapsed caret to clear stored bold mark")
	}
	app.Type(composerEditorSel, " tail")
	app.Settle()
	if got := a.composer.markdown(); got != "plain **strong** tail" {
		t.Fatalf("draft after stored-mark typing = %q, want %q", got, "plain **strong** tail")
	}

	// Switch to Markdown mode: preserves draft, persists preference, keeps focus,
	// keeps the same mounted textbox node (no mobile keyboard bounce),
	// keeps the floating BubbleMenu open with ALL explicit Markdown formatting tools,
	// and keeps Libadwaita context menu + tap-to-toggle working identically.
	textboxID := app.Find(composerEditorTextbox).ID
	app.Press("id:composer-mode-markdown")
	app.Settle()
	if gotID := app.Find(composerEditorTextbox).ID; gotID != textboxID {
		t.Fatalf("switching to Markdown mode remounted textbox node (%d -> %d)", textboxID, gotID)
	}
	if !a.isComposerMarkdownMode() || !prefs.Get().ComposerMarkdownMode {
		t.Fatal("expected Markdown mode enabled and persisted")
	}
	if got := a.composer.markdown(); got != "plain **strong** tail" {
		t.Fatalf("draft changed on switch to Markdown mode: %q", got)
	}
	if !composerInputFocused(app) {
		t.Fatal("switching to Markdown mode lost composer focus")
	}
	// All formatting tools stay available in Markdown mode and insert explicit syntax.
	app.Find("id:rich-editor-bubble-toolbar >> label:Bold")
	app.Type(composerEditorSel, " ")
	app.Press("id:rich-editor-bubble-toolbar >> label:Bold")
	app.Settle()
	app.Type(composerEditorSel, "md")
	app.Settle()
	if got := a.composer.markdown(); got != "plain **strong** tail **md**" {
		t.Fatalf("explicit Markdown Bold = %q, want %q", got, "plain **strong** tail **md**")
	}

	// Tapping the focused Markdown input toggles the BubbleMenu off and back on.
	app.Press(composerEditorTextbox)
	app.Settle()
	if app.Exists("id:rich-editor-bubble-toolbar") {
		t.Fatal("tap while focused in Markdown mode should hide bubble menu")
	}
	app.Press(composerEditorTextbox)
	app.Settle()
	app.Find("id:rich-editor-bubble-toolbar")

	// Switch back to Rich Text mode.
	app.Press("id:composer-mode-rich")
	app.Settle()
	if gotID := app.Find(composerEditorTextbox).ID; gotID != textboxID {
		t.Fatalf("switching back to Rich Text mode remounted textbox node (%d -> %d)", textboxID, gotID)
	}
	if a.isComposerMarkdownMode() || prefs.Get().ComposerMarkdownMode {
		t.Fatal("expected Rich Text mode restored and persisted")
	}
	app.Find("id:rich-editor-bubble-toolbar >> label:Bold")
	if got := a.composer.markdown(); got != "plain **strong** tail **md**" {
		t.Fatalf("draft after round-trip back to Rich Text = %q", got)
	}
	if !composerInputFocused(app) {
		t.Fatal("switching back to Rich Text mode lost composer focus")
	}

	// Switch to Markdown mode and verify right-click still shows Libadwaita edit menu.
	app.Press("id:composer-mode-markdown")
	app.Settle()
	app.RightClick(composerEditorSel)
	app.Settle()
	for _, label := range []string{"Undo", "Redo", "Cut", "Copy", "Paste", "Delete", "Select All"} {
		if !app.Exists("label:" + label) {
			t.Fatalf("expected Libadwaita %q item in Markdown mode context menu", label)
		}
	}
	if app.Exists("label:Formatting") {
		t.Fatal("did not expect Formatting submenu in Markdown mode context menu")
	}
}

func TestComposerEscapeClosesSuggestionsBeforeReply(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!escape:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
		s.Members[rid] = []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice"}}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.Environment(core.Environment{Locale: "en-US", HardwareKeyboard: true}))
	app.Settle()
	a.composer.replyTo.Set(&state.ReplyRef{EventID: "$r1", Sender: "@alice:example.org", SenderName: "Alice", Snippet: "hello"})
	app.Settle()

	app.Type(composerEditorSel, "@a")
	app.Settle()
	app.Find("id:composer-suggest-popup")
	app.Key("escape")
	app.Settle()
	if app.Exists("id:composer-suggest-popup") {
		t.Fatal("Escape did not close the suggestions")
	}
	if a.composer.replyTo.Get() == nil || a.composer.markdown() != "@a" {
		t.Fatalf("Escape on the suggestions changed the composer: reply %v, draft %q", a.composer.replyTo.Get(), a.composer.markdown())
	}

	// A query without rows leaves Escape to the composer.
	app.Type(composerEditorSel, " @zzz")
	app.Settle()
	if app.Exists("id:composer-suggest-popup") {
		t.Fatal("suggestions opened without a match")
	}
	app.Key("escape")
	app.Settle()
	if a.composer.replyTo.Get() != nil {
		t.Fatal("Escape did not cancel the reply")
	}
}

func TestComposerBubbleMenuWrapsOnNarrowScreen(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!narrow:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PhoneRoom"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSAndroid, Idiom: core.IdiomPhone}))
	a.selectRoom(rid)
	app.Settle()

	app.Type(composerEditorSel, "hi")
	app.Settle()

	// On Android, tapping a focused caret opens the native edit menu (with our
	// custom "Format" action) instead of auto-showing BubbleMenu on top of it.
	app.Advance(400 * time.Millisecond)
	app.Press("id:chat-composer >> id:rich-editor-content")
	app.Settle()
	if app.Exists("id:rich-editor-bubble-menu") {
		t.Fatal("bubble menu should not occlude native Android edit menu before Format is chosen")
	}
	if app.EditMenu == nil {
		t.Fatal("expected native touch edit menu to open on Android caret tap")
	}
	hasFormat := false
	for _, item := range app.EditMenuItems() {
		if item == "Format" {
			hasFormat = true
			break
		}
	}
	if !hasFormat {
		t.Fatalf("expected Format action in Android edit menu, got %v", app.EditMenuItems())
	}

	// Choosing "Format" dismisses the native edit menu and opens the 2-row BubbleMenu.
	app.ChooseEditMenuAction("format")
	app.Settle()
	if app.EditMenu != nil {
		t.Fatal("expected native edit menu to close after choosing Format")
	}
	app.Find("id:rich-editor-bubble-row-top")
	app.Find("id:rich-editor-bubble-row-bottom")
	bubble := app.Find("id:rich-editor-bubble-menu")
	if bubble.Frame.Origin.X < 0 || bubble.Frame.Origin.X+bubble.Frame.Size.Width > 360 {
		t.Fatalf("narrow bubble menu overflows 360pt screen: origin=%.1f width=%.1f", bubble.Frame.Origin.X, bubble.Frame.Size.Width)
	}

	// Tapping back in the editor dismisses the BubbleMenu.
	app.Advance(400 * time.Millisecond)
	app.Press("id:chat-composer >> id:rich-editor-content")
	app.Settle()
	if app.Exists("id:rich-editor-bubble-menu") {
		t.Fatal("expected tapping editor on Android to dismiss BubbleMenu")
	}
}

func TestComposerFormatsTheWholeDraftAfterSelectAll(t *testing.T) {
	for name, os := range map[string]core.OS{"Android": core.OSAndroid, "iOS": core.OSIOS} {
		t.Run(name, func(t *testing.T) {
			st := state.NewStore()
			rid := id.RoomID("!all:example.org")
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@me:example.org"
				s.Rooms[rid] = &state.Room{ID: rid, Name: "PhoneRoom"}
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			a.SetInitialRoom(rid)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: os, Idiom: core.IdiomPhone}))
			a.selectRoom(rid)
			app.Settle()
			app.Type(composerEditorSel, "hello there")
			app.LongPress("id:chat-composer >> id:rich-editor-content")
			app.ChooseEditAction(core.EditSelectAll)
			app.ChooseEditMenuAction("format")
			app.Settle()
			app.Press("id:rich-editor-bubble-toolbar >> label:Bold")
			app.Settle()
			if got := a.composer.markdown(); got != "**hello there**" {
				t.Fatalf("draft after Select All, Format and Bold = %q", got)
			}

			// A mention alone has nothing to format.
			doc, err := mxrich.DecodeMatrix(mxrich.MessageSchema(), "Alice", `<a href="https://matrix.to/#/@alice:example.org">Alice</a>`)
			if err != nil {
				t.Fatal(err)
			}
			app.Post(func() { a.composer.setDraft(mxrich.RichDraft(doc)) })
			app.Settle()
			app.LongPress("id:chat-composer >> id:rich-editor-mention")
			if items := app.EditMenuItems(); !slices.Contains(items, "Copy") || slices.Contains(items, "Format") {
				t.Fatalf("edit menu of a selected mention offers %v", items)
			}
		})
	}
}

func TestCompactRichEditorBubbleMenuEmojiHelperExcludedFromComposer(t *testing.T) {
	// 1. Composer (ProfileMessage without BubbleMenuEmoji) excludes the emoji button.
	_, compApp, _, compHandle := newRichEditorTestApp(t, mxrich.ProfileMessage, "hello", nil)
	compHandle.Focus()
	compApp.Settle()
	compApp.Press("id:test-rich-editor >> role:textbox")
	compApp.Settle()
	compApp.Find("id:rich-editor-bubble-toolbar")
	if compApp.Exists("id:rich-editor-bubble-toolbar >> label:Emoji") {
		t.Fatal("composer bubble toolbar must not include emoji helper button")
	}

	// 2. compactRichEditor (bio/topic) includes the emoji helper button and inserts custom emotes.
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{{
			Name: "Personal",
			Emojis: []state.CustomEmoji{{
				Shortcode: "spin",
				URL:       "mxc://example.org/spin",
				Body:      "Spin",
			}},
		}}
	}
	var val *core.Signal[mxrich.Draft]
	handle := newRichEditorHandle()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.rev = core.NewSignal[uint64](cx, 0)
		a.language = core.NewMemo(cx, func() string { return "en-US" })
		val = core.NewSignal(cx, mxrich.MarkdownDraft("hi"))
		return core.View{
			Style: core.Style{Width: core.Pt(560), Height: core.Pt(540), Padding: core.All(16)},
			Children: []core.Node{
				a.compactRichEditor(cx, compactRichEditorOptions{
					TestID:        "test-compact-editor",
					Handle:        handle,
					Draft:         val.Get,
					OnDraftChange: val.Set,
				}),
				core.View{
					TestID:  "outside-area",
					OnPress: func(core.PressEvent) {},
					Style:   core.Style{Position: core.Absolute, Right: core.Pt(8), Bottom: core.Pt(8), Width: core.Pt(40), Height: core.Pt(40)},
				},
			},
		}
	}, nsgotest.Size(560, 540), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	handle.Focus()
	app.Settle()
	app.Press("id:test-compact-editor >> role:textbox")
	app.Settle()

	app.Find("id:rich-editor-bubble-toolbar >> label:Emoji")
	app.Press("id:rich-editor-bubble-toolbar >> label:Emoji")
	app.Settle()
	app.Find("id:rich-editor-emoji-popover")
	if app.Exists("id:rich-editor-emoji-popover >> id:emoji-picker-tab-sticker") {
		t.Fatal("compact editor emoji popover must not show Stickers tab")
	}

	// Opening the floating emoji picker must not steal input focus from the editor.
	app.Key("!")
	app.Settle()
	if !strings.Contains(val.Get().MarkdownText(), "hi!") {
		t.Fatalf("editor lost focus when emoji popover opened: value = %q", val.Get().MarkdownText())
	}

	// Pressing outside the emoji popover closes it.
	app.Press("id:outside-area")
	app.Settle()
	if app.Exists("id:rich-editor-emoji-popover") {
		t.Fatal("expected pressing outside to close emoji popover")
	}

	// Reopen, switch to custom inline emoji tab, and insert :spin:.
	handle.Focus()
	app.Settle()
	app.Press("id:test-compact-editor >> role:textbox")
	app.Settle()
	app.Press("id:rich-editor-bubble-toolbar >> label:Emoji")
	app.Settle()
	app.Press("id:rich-editor-emoji-popover >> id:emoji-picker-tab-inline")
	app.Settle()
	app.Press("id:rich-editor-emoji-popover >> id:custom-emoji-picker-list >> role:button")
	app.Settle()
	if app.Exists("id:rich-editor-emoji-popover") {
		t.Fatal("expected emoji popover to close after selecting an emote")
	}
	if !strings.Contains(val.Get().MarkdownText(), ":spin:") {
		t.Fatalf("compact editor value = %q, want to contain :spin:", val.Get().MarkdownText())
	}
}

func TestComposerRichTextSendsASTWithoutBackslashEscapes(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!ast:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	spy := &sendKeySpy{calls: make(chan sendKeyCall, 8)}
	a.composerSendHook = spy

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.Environment(core.Environment{Locale: "en-US", HardwareKeyboard: true}))
	app.Settle()

	// 1. Typing literal Markdown punctuation in Rich Text mode sends the AST
	// directly with zero backslashes and no spurious HTML formatting.
	const literal = `[link](https://example.org) 2 * 3 ~5 a < b C:\path (**raw**)`
	app.Type(composerEditorSel, literal)
	app.Settle()
	app.Key("enter")
	call := spy.next(t)
	if !call.draft.IsRich() {
		t.Fatal("expected Rich Text composer to send live AST draft")
	}
	msg := matrix.BuildDraftContent(call.draft, call.formatted, nil, nil)
	if msg.Format != "" || msg.FormattedBody != "" || msg.Body != literal {
		t.Fatalf("rich AST send = %+v, want literal plain %q", msg, literal)
	}

	// 2. Plain send (Ctrl+Enter) in Rich Text mode also emits clean text with no backslashes.
	app.Type(composerEditorSel, literal)
	app.Settle()
	app.Key("ctrl+enter")
	plainCall := spy.next(t)
	if !plainCall.draft.IsRich() || plainCall.formatted {
		t.Fatalf("expected unformatted rich AST send, got rich=%v formatted=%v", plainCall.draft.IsRich(), plainCall.formatted)
	}
	plainMsg := matrix.BuildDraftContent(plainCall.draft, plainCall.formatted, nil, nil)
	if plainMsg.Format != "" || plainMsg.FormattedBody != "" || plainMsg.Body != literal {
		t.Fatalf("plain rich AST send = %+v, want literal %q", plainMsg, literal)
	}

	// 3. Command-escaped "// **bold**" strips one '/' from the AST while keeping formatting.
	app.Type(composerEditorSel, "// **bold**")
	app.Settle()
	app.Key("enter")
	escCall := spy.next(t)
	if !escCall.draft.IsRich() {
		t.Fatal("expected AST draft for // escaped message")
	}
	escMsg := matrix.BuildDraftContent(escCall.draft, escCall.formatted, nil, nil)
	if escMsg.Body != "/ bold" || escMsg.Format != event.FormatHTML || escMsg.FormattedBody != "/ <strong>bold</strong>" {
		t.Fatalf("// escaped rich AST send = %+v", escMsg)
	}

	// 4. Slash commands in Rich Text mode keep cs.text unescaped.
	app.Type(composerEditorSel, "/me **hi** [1]")
	app.Settle()
	if got := a.composer.markdown(); got != "/me **hi** [1]" {
		t.Fatalf("slash command draft = %q, want unescaped %q", got, "/me **hi** [1]")
	}
	a.composer.setText("")
	app.Settle()

	// 5. Markdown mode sends raw Markdown (doc == nil) and parses through mxrich cleanly.
	a.setComposerMarkdownMode(true)
	app.Settle()
	app.Type(composerEditorSel, `**bold** and \*literal\*`)
	app.Settle()
	app.Key("enter")
	mdCall := spy.next(t)
	if mdCall.draft.IsRich() {
		t.Fatal("expected Markdown mode to send raw Markdown draft")
	}
	mdMsg := matrix.BuildDraftContent(mdCall.draft, mdCall.formatted, nil, nil)
	if mdMsg.Format != event.FormatHTML || mdMsg.FormattedBody != "<strong>bold</strong> and *literal*" || mdMsg.Body != "bold and *literal*" {
		t.Fatalf("markdown mode send = %+v", mdMsg)
	}

	// 6. Editing a plain message containing literal "**raw**" in Rich Text mode
	// preserves it as literal text instead of parsing it as bold Markdown.
	a.setComposerMarkdownMode(false)
	app.Settle()
	plainOrig := &state.Message{
		EventID: "$plain1",
		RoomID:  rid,
		Sender:  "@me:example.org",
		MsgType: string(event.MsgText),
		Body:    "**raw** [link](https://example.org)",
	}
	a.startEditMessage(a.composer, plainOrig)
	app.Settle()
	editDraft := a.composer.draft.Get()
	if !editDraft.IsRich() {
		t.Fatal("expected startEditMessage to hydrate rich AST draft")
	}
	editEncoded := matrix.BuildDraftContent(editDraft, true, nil, nil)
	if editEncoded.Format != "" || editEncoded.FormattedBody != "" || editEncoded.Body != plainOrig.Body {
		t.Fatalf("editing plain message altered formatting: %+v", editEncoded)
	}

	// 7. Switching rooms preserves the live Rich Text AST (including resolved
	// customEmote atoms) without Markdown round-tripping.
	a.composer.cancelEdit()
	other := id.RoomID("!other:example.org")
	st.WithLock(func(s *state.Store) {
		s.Rooms[other] = &state.Room{ID: other, Name: "Other"}
	})
	if !a.composer.editor.InsertCustomEmote("mxc://example.org/custom", "wave", "Custom Wave") {
		t.Fatal("InsertCustomEmote failed")
	}
	app.Settle()
	beforeSwitch := a.composer.draft.Get()
	if !beforeSwitch.IsRich() {
		t.Fatal("expected rich draft before room switch")
	}
	a.selectRoom(other)
	app.Settle()
	a.selectRoom(rid)
	app.Settle()
	afterSwitch := a.composer.draft.Get()
	if !afterSwitch.IsRich() {
		t.Fatal("expected rich draft preserved after room switch")
	}
	switchEncoded := matrix.BuildDraftContent(afterSwitch, true, nil, nil)
	if !strings.Contains(switchEncoded.FormattedBody, `src="mxc://example.org/custom"`) {
		t.Fatalf("room switch lost customEmote mxc URI: %+v", switchEncoded)
	}
}
