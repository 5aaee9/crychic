// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestExtractEditNewContent(t *testing.T) {
	t.Parallel()
	ev := &database.Event{
		RoomID: id.RoomID("!r:ex"),
		Decrypted: []byte(`{
			"body": "* updated",
			"msgtype": "m.text",
			"m.new_content": {
				"body": "updated **text**",
				"format": "org.matrix.custom.html",
				"formatted_body": "updated <strong>text</strong>",
				"msgtype": "m.text"
			}
		}`),
	}
	ec, ok := extractEditNewContent(ev)
	if !ok {
		t.Fatal("expected extractEditNewContent ok=true")
	}
	if ec.Body != "updated **text**" || ec.FormattedBody != "updated <strong>text</strong>" || ec.MsgType != "m.text" {
		t.Fatalf("unexpected edit content: %+v", ec)
	}
}

func TestEditContentReplacesLinkPreview(t *testing.T) {
	t.Parallel()
	msg := &state.Message{
		MsgType:     "m.text",
		Body:        "https://old.example",
		LinkPreview: &state.LinkPreview{URL: "https://old.example", Title: "Old"},
	}
	ec, _ := extractEditNewContent(&database.Event{Content: []byte(`{"m.new_content":{"msgtype":"m.text","body":"now https://new.example"}}`)})
	ec.applyTo(msg)
	if msg.LinkPreview != nil || msg.PreviewURL != "https://new.example" {
		t.Fatalf("after edit: preview %+v, url %q; want the old preview dropped and the new link a candidate", msg.LinkPreview, msg.PreviewURL)
	}

	ec, _ = extractEditNewContent(&database.Event{Content: []byte(`{"m.new_content":{"msgtype":"m.text","body":"https://b.example","com.beeper.linkpreviews":[{"matched_url":"https://b.example","og:title":"B"}]}}`)})
	ec.applyTo(msg)
	if msg.LinkPreview == nil || msg.LinkPreview.Title != "B" || msg.PreviewURL != "" {
		t.Fatalf("after bundled edit: preview %+v, url %q", msg.LinkPreview, msg.PreviewURL)
	}
}

func TestMessageLink(t *testing.T) {
	t.Parallel()
	// A room version 12 room ID names no server, so via is all that routes the link.
	got := messageLink("!abc", "$evt123", []string{"a.org", "b.org"})
	want := "https://matrix.to/#/%21abc/$evt123?via=a.org&via=b.org"
	if got != want {
		t.Fatalf("messageLink = %q, want %q", got, want)
	}
	var s *Service
	if pending := s.MessageLink("!abc:example.org", "~hicli-1", ""); pending != "" {
		t.Fatalf("expected empty link for pending local echo, got %q", pending)
	}
}

func TestRoomLink(t *testing.T) {
	t.Parallel()
	// A room version 12 room ID names no server, so via is all that routes a join.
	if got, want := roomLink("!abc", []string{"a.org", "b.org"}), "https://matrix.to/#/%21abc?via=a.org&via=b.org"; got != want {
		t.Fatalf("roomLink = %q, want %q", got, want)
	}
	var s *Service
	if got := s.RoomLink(""); got != "" {
		t.Fatalf("RoomLink of no room = %q, want empty", got)
	}
}
