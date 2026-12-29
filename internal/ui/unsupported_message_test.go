// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestUnsupportedMessageRenderingAndActions(t *testing.T) {
	rid := id.RoomID("!unsup:example.org")
	me := id.UserID("@me:example.org")
	alice := id.UserID("@alice:example.org")
	now := time.Now()

	unsup := &state.Message{
		EventID:         "$poll1",
		RoomID:          rid,
		Sender:          me,
		SenderName:      "Me",
		SenderAbbr:      "M",
		Timestamp:       now,
		UnsupportedType: "m.poll.start",
		FormattedBody:   "<b>ignored</b>",
	}
	if messageEditableBy(unsup, me) {
		t.Fatal("unsupported message must not be editable")
	}
	if canForwardMessage(unsup) {
		t.Fatal("unsupported message must not be forwardable")
	}
	if usesRichMessageBody(unsup) || isFormattedMessage(unsup) {
		t.Fatal("unsupported placeholder must render as plain muted text")
	}
	if noticeFontStyle(&state.Message{MsgType: string(event.MsgNotice), UnsupportedType: "x"}) != core.FontStyleNormal {
		t.Fatal("unsupported message must not use notice italic style")
	}
	if messageSnapshotsEqual(&state.Message{EventID: "$1", UnsupportedType: "a"}, &state.Message{EventID: "$1", UnsupportedType: "b"}) {
		t.Fatal("messageSnapshotsEqual must detect UnsupportedType changes")
	}

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = me
		s.Rooms[rid] = &state.Room{
			ID:   rid,
			Name: "Polls",
			Preview: state.MessagePreview{
				Kind:       state.PreviewUnsupported,
				SenderSelf: true,
				Text:       "m.poll.start",
			},
		}
		s.UpsertMessageLocked(rid, unsup)
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$reply1",
			RoomID:     rid,
			Sender:     alice,
			SenderName: "Alice",
			SenderAbbr: "A",
			Timestamp:  now.Add(time.Second),
			MsgType:    string(event.MsgText),
			Body:       "answered",
			ReplyTo:    state.ReplyRefFromMessage(unsup),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	if stStyle := a.messageTextViewStyle(textview.PartRoot, unsup, 1); stStyle.Color != a.roles().TextSubtle {
		t.Fatalf("textview color = %v, want TextSubtle", stStyle.Color)
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	a.openMessageProperties(unsup)
	if src, _ := modalPayload[*matrix.MessageSource](a, "message-props"); src == nil || src.EventType != "m.poll.start" || !strings.Contains(src.OriginalJSON, `"type": "m.poll.start"`) {
		t.Fatalf("props fallback = %+v, want type m.poll.start", src)
	}
	a.openMessageProperties(&state.Message{EventID: "$u2", RoomID: rid, Sender: alice, MsgType: "org.example.card", UnsupportedType: "org.example.card"})
	if src, _ := modalPayload[*matrix.MessageSource](a, "message-props"); src == nil || src.EventType != "m.room.message" || !strings.Contains(src.OriginalJSON, `"msgtype": "org.example.card"`) {
		t.Fatalf("props fallback for unknown msgtype = %+v", src)
	}
	a.openMessageProperties(&state.Message{EventID: "$red", RoomID: rid, Sender: alice, MsgType: "m.text", Body: "secret", FormattedBody: "<b>secret</b>", IsRedacted: true})
	if src, _ := modalPayload[*matrix.MessageSource](a, "message-props"); src == nil || strings.Contains(src.OriginalJSON, "secret") || !strings.Contains(src.OriginalJSON, `"content": {}`) {
		t.Fatalf("props fallback for redacted message = %+v", src)
	}
	a.dismissModal("message-props")
	a.selectRoom(rid)
	app.Advance(0)
	a.startReplyToMessage(a.composer, unsup)
	app.Advance(0)
	if ref := a.composer.replyTo.Get(); ref == nil || ref.UnsupportedType != "m.poll.start" {
		t.Fatalf("composer replyTo = %+v, want UnsupportedType=m.poll.start", ref)
	}
	texts := app.Texts()
	if !slices.Contains(texts, "不支持的消息（m.poll.start）") {
		t.Fatalf("expected unsupported placeholder text in rendered UI, got %v", texts)
	}
	if !slices.Contains(texts, "你：不支持的消息（m.poll.start）") && !slices.Contains(texts, "不支持的消息（m.poll.start）") {
		t.Fatalf("expected sidebar unsupported preview in rendered UI, got %v", texts)
	}
}
