// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"crychic/internal/hicli/database"
	"maunium.net/go/mautrix/event"
)

func TestDisplayedContentFromEvent(t *testing.T) {
	t.Parallel()
	service := &Service{roomState: testRoomState(nil), eventCache: newEventLRU(8)}
	for _, sample := range []struct {
		name, content string
		html          bool
		want          string
	}{
		{"ordinary quote", `{"msgtype":"m.text","body":"> <@a:x.org> quoted\n\nanswer"}`, false, "> <@a:x.org> quoted\n\nanswer"},
		{"unknown format", `{"msgtype":"m.text","body":"plain","format":"custom","formatted_body":"unknown"}`, false, "plain"},
		{"blank HTML", `{"msgtype":"m.text","body":"plain","format":"org.matrix.custom.html","formatted_body":"  "}`, false, "plain"},
		{"reply with quote", `{"msgtype":"m.text","body":"> <@a:x.org> original\n\n> <@b:x.org> quoted\n\nanswer","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, false, "> <@b:x.org> quoted\n\nanswer"},
		{"HTML reply", `{"msgtype":"m.text","body":"answer","format":"org.matrix.custom.html","formatted_body":"<mx-reply>original</mx-reply><b>answer</b>","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, true, "<b>answer</b>"},
		{"quote only", `{"msgtype":"m.text","body":"> <@a:x.org> original\n\n","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`, false, ""},
	} {
		t.Run(sample.name, func(t *testing.T) {
			message := service.convertEvent(&database.Event{RoomID: "!room:x.org", ID: "$message", Type: event.EventMessage.Type, Content: []byte(sample.content)})
			got := message.Body
			if sample.html {
				got = message.FormattedBody
			} else if strings.TrimSpace(message.FormattedBody) != "" {
				t.Fatalf("unexpected HTML: %q", message.FormattedBody)
			}
			if got != sample.want {
				t.Fatalf("got %q, want %q", got, sample.want)
			}
		})
	}
}

func TestDisplayedContentEditedReply(t *testing.T) {
	t.Parallel()
	service := &Service{roomState: testRoomState(nil), eventCache: newEventLRU(8)}
	original := &database.Event{
		RoomID: "!room:x.org", ID: "$message", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"same","format":"org.matrix.custom.html","formatted_body":"<b>same</b>","m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}}}`),
	}
	before := service.convertEvent(original)
	if before.FormattedBody != "<b>same</b>" {
		t.Fatalf("before edit: %+v", before)
	}
	original.LastEditRowID = 2
	service.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$edit",
		Decrypted: []byte(`{"m.new_content":{"msgtype":"m.text","body":"same","format":"org.matrix.custom.html","formatted_body":"<mx-reply>original</mx-reply><i>same</i>"}}`),
	})
	message := service.convertEvent(original)
	if before.EventID != message.EventID || message.FormattedBody != "<i>same</i>" {
		t.Fatalf("edit: %+v", message)
	}
	editContent{Body: "> <@a:x.org> original\n\nnew"}.applyTo(message)
	if message.FormattedBody != "" || message.Body != "new" {
		t.Fatalf("plain edit: %+v", message)
	}
}
