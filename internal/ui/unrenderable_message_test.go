// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestUnrenderableMessageShowsPlaceholder(t *testing.T) {
	rid := id.RoomID("!unrender:example.org")
	me := id.UserID("@me:example.org")
	alice := id.UserID("@alice:example.org")
	now := time.Now()

	blank := &state.Message{
		EventID:       "$img",
		RoomID:        rid,
		Sender:        alice,
		SenderName:    "Alice",
		SenderAbbr:    "A",
		Timestamp:     now,
		MsgType:       string(event.MsgNotice),
		Body:          "https://example.org",
		FormattedBody: `<img href="https://example.org"/>`,
		Unrenderable:  true,
	}
	if usesRichMessageBody(blank) || isFormattedMessage(blank) {
		t.Fatal("an unrenderable message must show its placeholder as plain text")
	}
	if noticeFontStyle(blank) != core.FontStyleNormal {
		t.Fatal("an unrenderable notice must not use the notice italic style")
	}
	if messageLinks(blank) != nil {
		t.Fatal("an unrenderable message shows no links")
	}
	if translatableMessage(blank) {
		t.Fatal("an unrenderable message has no text to translate")
	}
	if messageSnapshotsEqual(&state.Message{EventID: "$1"}, &state.Message{EventID: "$1", Unrenderable: true}) {
		t.Fatal("messageSnapshotsEqual must detect Unrenderable changes")
	}

	en, zh := locales.In("en"), locales.In("zh-Hans")
	if got := formatMessageBodyText(en, blank); got != "Unable to load message" {
		t.Fatalf("en body = %q", got)
	}
	if got := formatMessageBodyText(zh, blank); got != "无法加载消息" {
		t.Fatalf("zh body = %q", got)
	}
	if s, txt := formatMessagePreview(en, state.MessagePreview{Kind: state.PreviewUnrenderable, SenderName: "Alice"}); s != "Alice" || txt != "Unable to load message" {
		t.Fatalf("en preview = (%q, %q)", s, txt)
	}
	if got := formatReplyRefSnippet(zh, &state.ReplyRef{Snippet: "https://example.org", Unrenderable: true, Resolved: true}); got != "无法加载消息" {
		t.Fatalf("zh reply = %q", got)
	}

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = me
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.UpsertMessageLocked(rid, blank)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	a.selectRoom(rid)
	app.Advance(0)
	if texts := app.Texts(); !slices.Contains(texts, "无法加载消息") {
		t.Fatalf("expected the placeholder in the timeline, got %v", texts)
	}
	a.startReplyToMessage(a.composer, blank)
	app.Advance(0)
	if ref := a.composer.replyTo.Get(); ref == nil || !ref.Unrenderable {
		t.Fatalf("composer replyTo = %+v, want Unrenderable", ref)
	}
}
