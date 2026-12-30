// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"strings"
	"testing"

	"crychic/internal/state"
)

func TestRequestForMessage(t *testing.T) {
	languages := LanguagePair{Target: "ja"}
	message := &state.Message{RoomID: "!room:x.org", EventID: "$message", Body: "answer", FormattedBody: "<b>answer</b>"}
	for _, tc := range []struct {
		html   string
		format TextFormat
		want   string
	}{{"<b>answer</b>", TextHTML, "<b>answer</b>"}, {"  ", TextPlain, "answer"}} {
		message.FormattedBody = tc.html
		ref, request, ok := RequestForMessage(message, languages)
		if !ok || ref.RoomID != "!room:x.org" || ref.EventID != "$message" || request.Languages != languages || request.Format != tc.format || len(request.Segments) != 1 || request.Segments[0].Text != tc.want {
			t.Fatalf("got %+v, %+v, %v", ref, request, ok)
		}
	}
	message.Body = ""
	if _, _, ok := RequestForMessage(message, languages); ok {
		t.Fatal("accepted empty reply")
	}
}
func TestTranslationSkipsUnavailableMessages(t *testing.T) {
	t.Parallel()
	for _, message := range []state.Message{{IsRedacted: true}, {IsPending: true}, {DecryptionError: "unavailable"}} {
		message.RoomID, message.EventID, message.Body = "!room:x.org", "$message", "text"
		if _, _, ok := RequestForMessage(&message, LanguagePair{Target: "ja"}); ok {
			t.Errorf("accepted unavailable message: %+v", message)
		}
	}
}

func TestTranslationSkipsStickerAndFilenameOnlyMedia(t *testing.T) {
	t.Parallel()
	skipped := []state.Message{
		// Sticker bodies are shortcodes or filenames, not message text.
		{IsSticker: true, Body: ":wave:"},
		{IsSticker: true, Body: "Sticker"},
		{MediaMXC: "mxc://x.org/media", MediaFilename: "photo.png", Body: "photo.png"},
	}
	for i := range skipped {
		message := skipped[i]
		message.RoomID, message.EventID = "!room:x.org", "$message"
		if _, _, ok := RequestForMessage(&message, LanguagePair{Target: "ja"}); ok {
			t.Errorf("accepted skipped message: %+v", message)
		}
	}

	// A media message with a real caption still translates.
	captioned := state.Message{
		RoomID: "!room:x.org", EventID: "$message",
		MediaMXC: "mxc://x.org/media", MediaFilename: "photo.png", Body: "look at this",
	}
	if _, request, ok := RequestForMessage(&captioned, LanguagePair{Target: "ja"}); !ok ||
		len(request.Segments) != 1 || request.Segments[0].Text != "look at this" {
		t.Fatalf("rejected captioned media: %+v", request)
	}
}

func TestProtectDraft(t *testing.T) {
	t.Parallel()
	draft := "Ask @alice:example.org in #general:example.org about `fmt.Println()` :party_cat: and [docs](https://example.com/a?x=1) at 10:30:00"
	protected := ProtectDraft(draft)
	if !protected.HasTranslatableText() {
		t.Fatal("expected translatable text")
	}
	masked := protected.MaskedText()
	for _, forbidden := range []string{"@alice:example.org", "#general:example.org", "`fmt.Println()`", ":party_cat:", "https://example.com/a?x=1"} {
		if strings.Contains(masked, forbidden) {
			t.Fatalf("masked draft leaked protected token %q: %q", forbidden, masked)
		}
	}
	if !strings.Contains(masked, "10:30:00") {
		t.Fatalf("timestamp 10:30:00 was unexpectedly masked: %q", masked)
	}
	// Simulate a provider lowercasing placeholder tokens.
	lowercased := strings.ReplaceAll(masked, "CRYCHICTOKEN", "crychictoken")
	if got := protected.Restore(lowercased); got != draft {
		t.Fatalf("restored = %q, want %q", got, draft)
	}

	fenced := "Hello\n```go\nvar x = @bob:example.org\n```\nWorld"
	protectedFence := ProtectDraft(fenced)
	if strings.Contains(protectedFence.MaskedText(), "var x") {
		t.Fatalf("fenced code block leaked into masked text: %q", protectedFence.MaskedText())
	}
	if got := protectedFence.Restore(protectedFence.MaskedText()); got != fenced {
		t.Fatalf("restored fenced = %q, want %q", got, fenced)
	}

	onlyTokens := ProtectDraft("!room:example.org @alice:example.org :wave: `code()` https://example.org [Alice](https://matrix.to/#/@alice:example.org)")
	if onlyTokens.HasTranslatableText() {
		t.Fatalf("expected no translatable text, got masked %q", onlyTokens.MaskedText())
	}

	mentionDraft := "Ask [Alice](https://matrix.to/#/@alice:example.org) in [#general](matrix:r/general:example.org)"
	protectedMention := ProtectDraft(mentionDraft)
	if strings.Contains(protectedMention.MaskedText(), "Alice") || strings.Contains(protectedMention.MaskedText(), "#general") {
		t.Fatalf("Matrix mention link leaked into masked text: %q", protectedMention.MaskedText())
	}
	if got := protectedMention.Restore(protectedMention.MaskedText()); got != mentionDraft {
		t.Fatalf("restored mention draft = %q, want %q", got, mentionDraft)
	}
}
