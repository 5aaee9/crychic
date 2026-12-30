// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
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
