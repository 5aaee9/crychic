// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestComposerAsksWhichImageAnAmbiguousShortcodeMeans(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		packs := sameNamedWavePacks()
		a, app, spy := emoteChoiceTestApp(t, packs)
		index := matrix.NewEmoteIndex(packs)

		app.Type(composerEditorSel, "hi :wave: and :bark: again :wave:")
		app.Key("enter")
		spy.assertNone(t, app)
		if got := a.composer.text.Get(); got != "hi :wave: and :bark: again :wave:" {
			t.Fatalf("draft changed while waiting for a choice: %q", got)
		}
		app.Find("id:composer-emote-choice")
		app.Find("text:Choose the image to send for :wave:")
		var labels []string
		for _, n := range app.Query("id:composer-emote-choice-option") {
			labels = append(labels, n.Props.Label)
		}
		want := []string{"Cats · Cat Club", "Cats · Cat Corner", "Dogs", "Emoji"}
		if !slices.Equal(labels, want) {
			t.Fatalf("options = %v, want %v", labels, want)
		}

		// Choosing the second Cats pack fixes every :wave: and moves on to :bark:.
		app.Press("label:Cats · Cat Corner")
		app.Advance(0)
		spy.assertNone(t, app)
		corner := index.TokenFor(packs[1], packs[1].Emojis[0])
		if !strings.HasPrefix(corner, "wave/cats~") {
			t.Fatalf("token for the second Cats pack = %q", corner)
		}
		if got, want := a.composer.text.Get(), "hi :"+corner+": and :bark: again :"+corner+":"; got != want {
			t.Fatalf("draft after first choice = %q, want %q", got, want)
		}
		app.Find("text:Choose the image to send for :bark:")

		app.Press("label:Birds")
		got := spy.next(t)
		if want := "hi :" + corner + ": and :bark/birds: again :" + corner + ":"; got.text != want || !got.formatted {
			t.Fatalf("sent %+v, want formatted %q", got, want)
		}
		if a.composer.text.Get() != "" || a.composer.emoteChoice.Get() != nil {
			t.Fatalf("composer not cleared after send: %q, %+v", a.composer.text.Get(), a.composer.emoteChoice.Get())
		}
		if len(app.Query("id:composer-emote-choice")) != 0 {
			t.Fatal("choice bar still shown after send")
		}
	})
}

func TestComposerEmoteChoiceGoesAwayWhenDraftChangesOrIsDismissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, app, spy := emoteChoiceTestApp(t, sameNamedWavePacks())

		app.Type(composerEditorSel, ":wave:")
		app.Key("enter")
		spy.assertNone(t, app)
		app.Find("id:composer-emote-choice")
		app.Press("id:composer-emote-choice-dismiss")
		app.Advance(0)
		if len(app.Query("id:composer-emote-choice")) != 0 || a.composer.text.Get() != ":wave:" {
			t.Fatalf("dismiss left bar=%d draft=%q", len(app.Query("id:composer-emote-choice")), a.composer.text.Get())
		}

		app.Key("enter")
		spy.assertNone(t, app)
		app.Find("id:composer-emote-choice")
		a.composer.text.Set(":wave/dogs:")
		app.Advance(0)
		if len(app.Query("id:composer-emote-choice")) != 0 {
			t.Fatal("choice bar outlived the draft it was for")
		}
		app.Focus(composerEditorSel)
		app.Key("enter")
		if got := spy.next(t); got.text != ":wave/dogs:" {
			t.Fatalf("sent %+v", got)
		}

		// Plain text sends skip the check: nothing turns into an image there.
		app.Type(composerEditorSel, ":wave:")
		app.Key("ctrl+enter")
		if got := spy.next(t); got.text != ":wave:" || got.formatted {
			t.Fatalf("plain send = %+v", got)
		}
	})
}

func TestComposerEmoteChoiceSendAsPlainTextAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, app, spy := emoteChoiceTestApp(t, sameNamedWavePacks())

		app.Type(composerEditorSel, "**hi** :wave: and :bark:")
		app.Key("enter")
		spy.assertNone(t, app)
		app.Find("id:composer-emote-choice")

		// A second Enter keeps waiting for the user's choice.
		app.Key("enter")
		spy.assertNone(t, app)
		app.Find("id:composer-emote-choice")

		// Pressing "Send as plain text" sends the whole message unformatted.
		app.Press("id:composer-emote-choice-plain")
		got := spy.next(t)
		if got.text != "**hi** :wave: and :bark:" || got.formatted {
			t.Fatalf("plain action send = %+v, want unformatted plain text", got)
		}
		if a.composer.text.Get() != "" || a.composer.emoteChoice.Get() != nil {
			t.Fatalf("composer not cleared after plain action: %q, %+v", a.composer.text.Get(), a.composer.emoteChoice.Get())
		}
		if len(app.Query("id:composer-emote-choice")) != 0 {
			t.Fatal("choice bar still shown after plain action")
		}

		// Right-clicking the Send button also offers "Send as plain text".
		app.Type(composerEditorSel, "**bold** :wave:")
		app.RightClick("label:Send message")
		app.Advance(0)
		app.Press("text:Send as plain text")
		got = spy.next(t)
		if got.text != "**bold** :wave:" || got.formatted {
			t.Fatalf("context menu plain send = %+v, want unformatted plain text", got)
		}
		if a.composer.text.Get() != "" {
			t.Fatalf("composer not cleared after context menu plain send: %q", a.composer.text.Get())
		}
	})
}

func TestComposerEmoteChoiceUnicodeEmojiCollision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		packs := []state.CustomEmojiPack{
			{ID: "a", Name: "Cats", RoomID: "!cats:example.org", RoomName: "Cat Club", Emojis: []state.CustomEmoji{{Shortcode: "wave", URL: "mxc://example.org/cat"}}},
		}
		a, app, spy := emoteChoiceTestApp(t, packs)

		// Even a single pack colliding with a standard Unicode emoji prompts.
		app.Type(composerEditorSel, "hi :wave:")
		app.Key("enter")
		spy.assertNone(t, app)
		app.Find("id:composer-emote-choice")
		var labels []string
		for _, n := range app.Query("id:composer-emote-choice-option") {
			labels = append(labels, n.Props.Label)
		}
		if want := []string{"Cats", "Emoji"}; !slices.Equal(labels, want) {
			t.Fatalf("options = %v, want %v", labels, want)
		}

		// Choosing Emoji replaces :wave: with the Unicode glyph and sends.
		app.Press("label:Emoji")
		got := spy.next(t)
		if got.text != "hi 👋" || !got.formatted {
			t.Fatalf("emoji choice send = %+v, want formatted %q", got, "hi 👋")
		}
		if a.composer.text.Get() != "" || a.composer.emoteChoice.Get() != nil {
			t.Fatalf("composer not cleared: %q, %+v", a.composer.text.Get(), a.composer.emoteChoice.Get())
		}

		// Choosing the custom pack qualifies the token and sends.
		app.Type(composerEditorSel, "hi :wave:")
		app.Key("enter")
		spy.assertNone(t, app)
		app.Press("label:Cats")
		got = spy.next(t)
		if got.text != "hi :wave/cats:" || !got.formatted {
			t.Fatalf("pack choice send = %+v, want formatted %q", got, "hi :wave/cats:")
		}
	})
}

func TestComposerEmojiAutocomplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		packs := []state.CustomEmojiPack{
			{ID: "a", Name: "Cats", RoomID: "!cats:example.org", RoomName: "Cat Club", Emojis: []state.CustomEmoji{
				{Shortcode: "wave", URL: "mxc://example.org/wave"},
				{Shortcode: "blobcat", URL: "mxc://example.org/blobcat"},
			}},
		}
		a, app, _ := emoteChoiceTestApp(t, packs)

		// Single-char ASCII queries do not open suggestions (so :D / :) stay plain).
		app.Type(composerEditorSel, ":w")
		app.Advance(0)
		if len(app.Query("id:composer-suggest-popup")) != 0 {
			t.Fatal("popup opened for 1-char query :w")
		}

		// Two+ chars open suggestions with both custom inline emotes and Unicode emoji.
		app.Type(composerEditorSel, "ave")
		app.Advance(0)
		app.Find("id:composer-suggest-popup")
		app.Find("id:composer-suggest-popup >> text::wave/cats:")
		app.Find("id:composer-suggest-popup >> text::wave:")

		// Accepting the highlighted custom emote inserts its unique :token: and closes the popup.
		app.Key("enter")
		app.Advance(0)
		if got := a.composer.text.Get(); got != ":wave/cats: " {
			t.Fatalf("after accepting custom emote = %q, want %q", got, ":wave/cats: ")
		}
		if len(app.Query("id:composer-suggest-popup")) != 0 {
			t.Fatal("popup stayed open after accepting custom emote")
		}

		// Unicode emoji autocomplete inserts the glyph.
		app.Type("text::wave/cats: ", ":smile")
		app.Advance(0)
		app.Find("id:composer-suggest-popup >> text::smile:")
		app.Key("enter")
		app.Advance(0)
		if got := a.composer.text.Get(); got != ":wave/cats: 😄 " {
			t.Fatalf("after accepting unicode emoji = %q, want %q", got, ":wave/cats: 😄 ")
		}

		// Closing the shortcode with ':' dismisses the popup.
		app.Type("text::wave/cats: 😄 ", ":blobcat:")
		app.Advance(0)
		if len(app.Query("id:composer-suggest-popup")) != 0 {
			t.Fatal("popup stayed open after closing colon")
		}
	})
}

func TestDraftRendersEmotes(t *testing.T) {
	for text, want := range map[string]bool{
		"hello :wave:":         true,
		"//topic :wave:":       true,
		"/me waves :wave:":     true,
		"/NOTICE :wave:":       true,
		"/topic :wave:":        false,
		"/nick :wave:":         false,
		"/me\n:wave: on a new": true,
	} {
		if got := draftRendersEmotes(text); got != want {
			t.Errorf("draftRendersEmotes(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestEmoteCandidateLabels(t *testing.T) {
	got := emoteCandidateLabels([]matrix.EmoteCandidate{
		{PackName: "Cats", RoomName: "Cat Club"},
		{PackName: "Cats", RoomName: "Cat Corner"},
		{PackName: "Personal"},
		{PackName: "Dogs", RoomName: "Dog Room"},
		{PackName: "Same", RoomName: "Same"},
		{PackName: "Same", RoomName: "Other"},
	})
	want := []string{"Cats · Cat Club", "Cats · Cat Corner", "Personal", "Dogs", "Same", "Same · Other"}
	if !slices.Equal(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
}

func TestResolvedCustomEmoteAtomDoesNotTriggerAmbiguousChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		packs := sameNamedWavePacks()
		a, app, spy := emoteChoiceTestApp(t, packs)

		// Inserting a resolved customEmote atom with ambiguous shortcode "wave"
		// already carries its concrete mxc:// URI and must send immediately.
		if !a.composer.editor.InsertCustomEmote("mxc://example.org/dog", "wave", "Dog Wave") {
			t.Fatal("InsertCustomEmote returned false")
		}
		app.Settle()
		app.Focus(composerEditorSel)
		app.Key("enter")
		got := spy.next(t)
		if len(app.Query("id:composer-emote-choice")) != 0 {
			t.Fatal("resolved customEmote atom triggered ambiguity chooser")
		}
		if !got.draft.IsRich() {
			t.Fatal("expected rich AST draft")
		}
		enc := matrix.BuildDraftContent(got.draft, got.formatted, packs, nil)
		if !strings.Contains(enc.FormattedBody, `src="mxc://example.org/dog"`) {
			t.Fatalf("resolved customEmote atom lost mxc URI: %+v", enc)
		}
	})
}
