// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/roomstate"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestUnrenderableText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		msgType   string
		body      string
		formatted string
		want      bool
	}{
		{"outside image without alt", "m.text", "", `<img src="https://example.org/a.png">`, true},
		{"image with href only", "m.text", "https://example.org", `<img href="https://example.org"/>`, true},
		{"outside image in empty paragraph", "m.notice", "x", `<p><img src="https://example.org/a.png"/></p><br>`, true},
		{"empty markup", "m.text", "x", `<p> </p><div><span></span></div>`, true},
		{"blank plain body", "m.text", " \n ", "", true},
		{"blank emote", "m.emote", "", "", true},
		{"outside image with alt", "m.text", "", `<img src="https://example.org/a.png" alt="cat">`, false},
		{"outside image with title", "m.text", "", `<img src="https://example.org/a.png" title="cat">`, false},
		{"mxc image", "m.text", "", `<img src="mxc://example.org/abc">`, false},
		{"text beside outside image", "m.text", "", `hi <img src="https://example.org/a.png">`, false},
		{"link without text", "m.text", "", `<a href="https://example.org"></a>`, false},
		{"rule", "m.text", "", `<hr>`, false},
		{"code block", "m.text", "", "<pre><code>x</code></pre>", false},
		{"list", "m.text", "", "<ul><li></li></ul>", false},
		{"math", "m.text", "", `<span data-mx-maths="x^2"><code>x^2</code></span>`, false},
		{"math with an outside image", "m.text", "", `<div data-mx-maths="x^2"><img src="https://example.org/a.png"></div>`, false},
		{"plain body", "m.text", "hello", "", false},
		{"image message", "m.image", "", "", false},
		{"file caption", "m.file", "", `<img src="https://example.org/a.png">`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := unrenderableText(tc.msgType, tc.body, tc.formatted); got != tc.want {
				t.Fatalf("unrenderableText(%q, %q, %q) = %v, want %v", tc.msgType, tc.body, tc.formatted, got, tc.want)
			}
		})
	}
}

func TestConvertEventUnrenderable(t *testing.T) {
	t.Parallel()
	rid := id.RoomID("!unrender:example.org")
	s := &Service{
		roomState: testRoomState(map[id.RoomID]map[id.UserID]roomstate.Member{
			rid: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}},
		}),
	}
	ev := &database.Event{
		ID:      "$img",
		RoomID:  rid,
		Sender:  "@alice:example.org",
		Type:    event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"https://example.org","format":"org.matrix.custom.html","formatted_body":"<img href=\"https://example.org\"/>"}`),
	}
	msg := s.convertEvent(ev)
	if msg == nil || !msg.Unrenderable || msg.UnsupportedType != "" {
		t.Fatalf("got %+v, want Unrenderable without UnsupportedType", msg)
	}
	if !msg.AcceptsEdits() {
		t.Fatal("an unrenderable message must still accept edits")
	}
	if prev := BuildMessagePreview(msg, "@me:example.org", false); prev.Kind != state.PreviewUnrenderable {
		t.Fatalf("preview = %+v, want PreviewUnrenderable", prev)
	}
	if ref := state.ReplyRefFromMessage(msg); !ref.Unrenderable {
		t.Fatalf("reply ref = %+v, want Unrenderable", ref)
	}
	if ref := s.buildReplyRefFromEvent(ev); ref == nil || !ref.Unrenderable {
		t.Fatalf("reply ref from event = %+v, want Unrenderable", ref)
	}

	editContent{Body: "fixed"}.applyTo(msg)
	if msg.Unrenderable {
		t.Fatal("an edit with text must clear Unrenderable")
	}

	msg.Unrenderable = true
	msg.MarkRedacted("@alice:example.org", "Alice", "")
	if msg.Unrenderable {
		t.Fatal("a redacted message must not stay Unrenderable")
	}
}
