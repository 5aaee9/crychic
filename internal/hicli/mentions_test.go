// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"testing"
	"time"

	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestEventMentionsUser(t *testing.T) {
	ts := newSendTestServer(t)
	h := ts.client
	ctx := t.Context()

	evtWith := func(c *event.MessageEventContent) *event.Event {
		return &event.Event{
			RoomID: sendTestRoom, ID: "$m", Sender: "@alice:example.org",
			Type:    event.EventMessage,
			Content: event.Content{Parsed: c},
		}
	}
	if h.eventMentionsUser(ctx, evtWith(&event.MessageEventContent{MsgType: event.MsgText, Body: "hi"})) {
		t.Fatal("plain message should not count as a mention")
	}
	mention := evtWith(&event.MessageEventContent{
		MsgType:  event.MsgText,
		Body:     "hi",
		Mentions: &event.Mentions{UserIDs: []id.UserID{h.Account.UserID}},
	})
	if !h.eventMentionsUser(ctx, mention) {
		t.Fatal("direct user mention should count as a mention")
	}
	roomMention := evtWith(&event.MessageEventContent{
		MsgType:  event.MsgText,
		Body:     "@room",
		Mentions: &event.Mentions{Room: true},
	})
	if !h.eventMentionsUser(ctx, roomMention) {
		t.Fatal("room mention should count as a mention")
	}

	own := &database.Event{
		RoomID: sendTestRoom, ID: "$mine", Sender: h.Account.UserID,
		Type: event.EventMessage.Type, Timestamp: jsontime.UM(time.Now()),
		Content: []byte(`{"msgtype":"m.text","body":"mine"}`), Unsigned: []byte(`{}`),
	}
	if _, err := h.DB.Event.Upsert(ctx, own); err != nil {
		t.Fatal(err)
	}
	reply := evtWith(&event.MessageEventContent{
		MsgType: event.MsgText,
		Body:    "reply",
		RelatesTo: &event.RelatesTo{
			InReplyTo: &event.InReplyTo{EventID: "$mine"},
		},
	})
	if !h.eventMentionsUser(ctx, reply) {
		t.Fatal("reply to the user should count as a mention")
	}
}
