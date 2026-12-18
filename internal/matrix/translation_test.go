// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
	"crychic/internal/translation"
)

func TestTranslationRequestFromEvent(t *testing.T) {
	t.Parallel()
	service := &Service{eventCache: newEventLRU(8)}
	languages := translation.LanguagePair{Source: "en", Target: "zh-Hant"}
	for _, sample := range []struct {
		name, content string
		format        translation.TextFormat
		want          string
	}{
		{"ordinary quote", `{"msgtype":"m.text","body":"> <@a:x.org> quoted\n\nanswer"}`, translation.TextPlain, "> <@a:x.org> quoted\n\nanswer"},
		{"unknown format", `{"msgtype":"m.text","body":"plain","format":"custom","formatted_body":"unknown"}`, translation.TextPlain, "plain"},
		{"blank HTML", `{"msgtype":"m.text","body":"plain","format":"org.matrix.custom.html","formatted_body":"  "}`, translation.TextPlain, "plain"},
		{"reply with quote", `{"msgtype":"m.text","body":"> <@a:x.org> original\n\n> <@b:x.org> quoted\n\nanswer","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, translation.TextPlain, "> <@b:x.org> quoted\n\nanswer"},
		{"HTML reply", `{"msgtype":"m.text","body":"answer","format":"org.matrix.custom.html","formatted_body":"<mx-reply>original</mx-reply><b>answer</b>","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, translation.TextHTML, "<b>answer</b>"},
		{"quote only", `{"msgtype":"m.text","body":"> <@a:x.org> original\n\n","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, "", ""},
	} {
		t.Run(sample.name, func(t *testing.T) {
			message := service.convertEvent(&database.Event{RoomID: "!room:x.org", ID: "$message", Type: event.EventMessage.Type, Content: []byte(sample.content)})
			ref, request, ok := BuildTranslationRequest(message, languages)
			if sample.want == "" {
				if ok {
					t.Fatalf("unexpected translation: %+v", request)
				}
				return
			}
			if !ok || ref.RoomID != "!room:x.org" || ref.EventID != "$message" || request.Languages != languages ||
				request.Format != sample.format || len(request.Segments) != 1 || request.Segments[0].Text != sample.want {
				t.Fatalf("got %+v, %+v, %v", ref, request, ok)
			}
		})
	}
}

func TestTranslationRequestEditedReply(t *testing.T) {
	t.Parallel()
	service := &Service{eventCache: newEventLRU(8)}
	original := &database.Event{
		RoomID: "!room:x.org", ID: "$message", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"same","format":"org.matrix.custom.html","formatted_body":"<b>same</b>","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`),
	}
	languages := translation.LanguagePair{Target: "ja"}
	ref, before, ok := BuildTranslationRequest(service.convertEvent(original), languages)
	if !ok || before.Segments[0].Text != "<b>same</b>" {
		t.Fatalf("before edit: %+v", before)
	}
	original.LastEditRowID = 2
	service.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$edit",
		Decrypted: []byte(`{"m.new_content":{"msgtype":"m.text","body":"same","format":"org.matrix.custom.html","formatted_body":"<mx-reply>original</mx-reply><i>same</i>"}}`),
	})
	message := service.convertEvent(original)
	editedRef, after, ok := BuildTranslationRequest(message, languages)
	if !ok || ref != editedRef || after.Segments[0].Text != "<i>same</i>" {
		t.Fatalf("edit: %+v -> %+v", before, after)
	}
	editContent{Body: "> <@a:x.org> original\n\nnew"}.applyTo(message)
	_, plain, ok := BuildTranslationRequest(message, languages)
	if !ok || plain.Format != translation.TextPlain || plain.Segments[0].Text != "new" {
		t.Fatalf("plain edit: %+v", plain)
	}
}

func TestTranslationSkipsUnavailableMessages(t *testing.T) {
	t.Parallel()
	for _, message := range []state.Message{{IsRedacted: true}, {IsPending: true}, {DecryptionError: "unavailable"}} {
		message.RoomID, message.EventID, message.Body = "!room:x.org", "$message", "text"
		if _, _, ok := BuildTranslationRequest(&message, translation.LanguagePair{Target: "ja"}); ok {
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
		if _, _, ok := BuildTranslationRequest(&message, translation.LanguagePair{Target: "ja"}); ok {
			t.Errorf("accepted skipped message: %+v", message)
		}
	}

	// A media message with a real caption still translates.
	captioned := state.Message{
		RoomID: "!room:x.org", EventID: "$message",
		MediaMXC: "mxc://x.org/media", MediaFilename: "photo.png", Body: "look at this",
	}
	if _, request, ok := BuildTranslationRequest(&captioned, translation.LanguagePair{Target: "ja"}); !ok ||
		len(request.Segments) != 1 || request.Segments[0].Text != "look at this" {
		t.Fatalf("rejected captioned media: %+v", request)
	}
}

func TestProtectDraftForTranslation(t *testing.T) {
	t.Parallel()
	draft := "Ask @alice:example.org in #general:example.org about `fmt.Println()` :party_cat: and [docs](https://example.com/a?x=1) at 10:30:00"
	protected := ProtectDraftForTranslation(draft)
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
	protectedFence := ProtectDraftForTranslation(fenced)
	if strings.Contains(protectedFence.MaskedText(), "var x") {
		t.Fatalf("fenced code block leaked into masked text: %q", protectedFence.MaskedText())
	}
	if got := protectedFence.Restore(protectedFence.MaskedText()); got != fenced {
		t.Fatalf("restored fenced = %q, want %q", got, fenced)
	}

	onlyTokens := ProtectDraftForTranslation("@alice:example.org :wave: `code()` https://example.org")
	if onlyTokens.HasTranslatableText() {
		t.Fatalf("expected no translatable text, got masked %q", onlyTokens.MaskedText())
	}
}
