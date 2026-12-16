// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestBuildMessagePreviewMasksSpoilers(t *testing.T) {
	token := state.PreviewSpoilerToken
	const formatted = `<p>before <span data-mx-spoiler="plot"><b>secret</b></span> after</p>`
	const body = "before secret after"
	self := id.UserID("@me:x.org")
	for _, tc := range []struct {
		name    string
		msgType event.MessageType
		want    state.PreviewKind
	}{
		{"text", event.MsgText, state.PreviewText},
		{"emote", event.MsgEmote, state.PreviewEmote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &state.Message{
				Sender:        "@alice:x.org",
				SenderName:    "Alice",
				MsgType:       string(tc.msgType),
				Body:          body,
				FormattedBody: formatted,
			}
			p := BuildMessagePreview(m, self, false)
			if p.Kind != tc.want {
				t.Fatalf("preview = %+v", p)
			}
			if tc.want == state.PreviewText && p.SenderName != "Alice" {
				t.Fatalf("text preview sender = %q, want Alice", p.SenderName)
			}
			if tc.want == state.PreviewEmote && p.EmoteActorName != "Alice" {
				t.Fatalf("emote preview actor = %q, want Alice", p.EmoteActorName)
			}
			if p.Text != "before "+token+" after" || strings.Contains(p.Text, "secret") {
				t.Fatalf("preview text = %q, want masked spoiler", p.Text)
			}
		})
	}
}

func TestBuildMessagePreviewMasksEditedSpoiler(t *testing.T) {
	token := state.PreviewSpoilerToken
	rid := id.RoomID("!spoiler-edit:x.org")
	msg := &state.Message{
		EventID:  "$m",
		RoomID:   rid,
		Sender:   "@alice:x.org",
		MsgType:  "m.text",
		Body:     "before visible after",
		IsEdited: true,
	}
	edit := &database.Event{Content: []byte(`{"m.new_content":{
		"msgtype":"m.text","body":"before secret after","format":"org.matrix.custom.html",
		"formatted_body":"<p>before <span data-mx-spoiler>secret</span> after</p>"}}`)}
	ec, ok := extractEditNewContent(edit)
	if !ok {
		t.Fatal("extractEditNewContent failed")
	}
	ec.applyTo(msg)
	p := BuildMessagePreview(msg, "@me:x.org", false)
	if p.Text != "before "+token+" after" || strings.Contains(p.Text, "secret") {
		t.Fatalf("edited preview text = %q, want masked spoiler", p.Text)
	}
}

func TestReplyRefMasksSpoilers(t *testing.T) {
	token := state.PreviewSpoilerToken
	rid := id.RoomID("!spoiler-reply:x.org")
	s := newForwardTestService(rid)
	ev := &database.Event{
		ID: "$target", RoomID: rid, Sender: "@alice:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"before secret after","format":"org.matrix.custom.html",
			"formatted_body":"<p>before <span data-mx-spoiler>secret</span> after</p>"}`),
	}
	ref := s.replyRefWithEdit(ev, nil)
	if ref == nil || ref.Snippet != "before "+token+" after" || strings.Contains(ref.Snippet, "secret") {
		t.Fatalf("reply ref = %+v, want masked snippet", ref)
	}

	edit := &database.Event{Content: []byte(`{"m.new_content":{
		"msgtype":"m.text","body":"now secret","format":"org.matrix.custom.html",
		"formatted_body":"<p>now <span data-mx-spoiler>secret</span></p>"}}`)}
	ref = s.replyRefWithEdit(ev, edit)
	if ref == nil || ref.Snippet != "now "+token || strings.Contains(ref.Snippet, "secret") {
		t.Fatalf("edited reply ref = %+v, want masked snippet", ref)
	}
}

func TestForwardedSpoilerPreview(t *testing.T) {
	token := state.PreviewSpoilerToken
	rid := id.RoomID("!spoiler-fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"forward fallback","m.forwarded":{"sender":"@alice:x.org",
			"content":{"msgtype":"m.text","body":"before secret after","format":"org.matrix.custom.html",
				"formatted_body":"<p>before <span data-mx-spoiler>secret</span> after</p>"}}}`),
	})
	if msg == nil || msg.Forward == nil {
		t.Fatalf("convertEvent = %+v, want forward", msg)
	}
	p := BuildMessagePreview(msg, "@me:x.org", false)
	if p.Text != "before "+token+" after" || strings.Contains(p.Text, "secret") {
		t.Fatalf("forwarded preview = %q, want masked spoiler", p.Text)
	}
}
