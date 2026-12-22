// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// newMenuTestApp returns an App holding only what the message menu reads.
func newMenuTestApp(t *testing.T, st *state.Store) *App {
	t.Helper()
	a := &App{store: st}
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.transferState = newTransferState(cx)
		return core.View{}
	})
	return a
}

func menuLayout(sections []messageMenuSection) string {
	var groups []string
	for _, section := range resolveMessageMenuSections(sections) {
		var rows []string
		for _, entry := range section.Entries {
			switch entry.Kind {
			case messageMenuItem:
				rows = append(rows, entry.Action.ID)
			case messageMenuSplit:
				rows = append(rows, entry.Primary.ID+"|"+entry.Secondary.ID)
			case messageMenuSubmenu:
				var ids []string
				for _, item := range entry.Items {
					ids = append(ids, item.ID)
				}
				rows = append(rows, entry.Key+"("+strings.Join(ids, ",")+")")
			}
		}
		groups = append(groups, section.ID+":"+strings.Join(rows, " "))
	}
	return strings.Join(groups, " / ")
}

func requireMenuAction(t *testing.T, sections []messageMenuSection, id string) messageMenuAction {
	t.Helper()
	for _, section := range resolveMessageMenuSections(sections) {
		for _, entry := range section.Entries {
			for _, action := range []messageMenuAction{entry.Action, entry.Primary, entry.Secondary} {
				if action.ID == id {
					return action
				}
			}
			for _, action := range entry.Items {
				if action.ID == id {
					return action
				}
			}
		}
	}
	t.Fatalf("missing %s in %s", id, menuLayout(sections))
	return messageMenuAction{}
}

func TestMessageMenuVisibilityAndSeparators(t *testing.T) {
	var left, right bool
	first := messageMenuAction{ID: "a", When: func() bool { return left }}
	second := messageMenuAction{ID: "b", When: func() bool { return right }}
	empty := messageMenuSection{ID: "empty", Entries: []messageMenuEntry{menuItemEntry(messageMenuAction{When: func() bool { return false }})}}
	sections := []messageMenuSection{
		empty,
		{ID: "pair", Entries: []messageMenuEntry{menuSplitEntry(first, second)}},
		empty, empty,
		{ID: "group", Entries: []messageMenuEntry{menuSubmenuEntry("more", nil, nil, first, second)}},
		empty,
	}
	for _, tc := range []struct {
		left, right bool
		want        string
	}{
		{false, false, ""},
		{true, false, "pair:a / group:a"},
		{false, true, "pair:b / group:b"},
		{true, true, "pair:a|b / group:more(a,b)"},
	} {
		left, right = tc.left, tc.right
		if got := menuLayout(sections); got != tc.want {
			t.Errorf("left=%t right=%t: got %q, want %q", left, right, got, tc.want)
		}
		if sectionVisible(sections[1]) != (left || right) || sectionVisible(sections[4]) != (left || right) {
			t.Errorf("section visibility disagrees for left=%t right=%t", left, right)
		}
	}
}

func TestMessageMenuEventBranches(t *testing.T) {
	a := newMenuTestApp(t, loggedInStoreForI18nTest())
	msg := &state.Message{RoomID: "!room:example.org", EventID: "$event", Sender: "@alice:example.org", Body: "hello"}
	link := ""
	target := messageMenuTarget{Message: func() *state.Message { return msg }, HoveredLink: func() string { return link }}
	check := func(want string) {
		t.Helper()
		if got := menuLayout(a.buildMessageMenuSections(target)); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	const own = "interact:reply|reply-in-thread forward|select edit / content:copy-text translate more(copy-message-link,pin) / danger:delete"
	check(own)
	link = "https://example.org"
	check("link:open-link|copy-link / " + own)
	link = "javascript:void(0)"
	check("link:copy-link / " + own)
	msg.IsPending = true
	msg.TransactionID = "txn"
	check("unsent:cancel-send / content:copy-text")
	msg.SendError = "failed"
	check("unsent:retry-send cancel-send / content:copy-text")
	if !requireMenuAction(t, a.buildMessageMenuSections(target), "cancel-send").Destructive {
		t.Error("cancel must be destructive")
	}
	msg.IsPending, msg.TransactionID, msg.SendError = false, "", ""
	link = ""
	target.InThread = true
	check("interact:reply forward edit / content:copy-text translate more(copy-message-link,pin) / danger:delete")
	target.InThread = false
	target.Kind = messageMenuReplySnippet
	full := false
	target.ReplyTargetFull = func() bool { return full }
	check("interact:jump reply / content:copy-text copy-message-link / danger:delete")
	full = true
	check("interact:jump reply edit / content:copy-text copy-message-link / danger:delete")
	target.Kind = messageMenuText
	msg.Sender = "@bob:example.org"
	msg.ThreadRoot = "$thread"
	check("interact:reply forward|select / content:copy-text translate more(copy-message-link,pin,report)")
	msg.MarkRedacted("@bob:example.org", "Bob", "")
	check("interact:reply select / content:copy-message-link")
	msg.EventID = "~local"
	check("interact:reply select")
}

func TestMessageMenuContentAndAutoKind(t *testing.T) {
	a := newMenuTestApp(t, nil)
	msg := &state.Message{RoomID: "!room:example.org", EventID: "$event", Sender: "@bob:example.org", Body: "photo.png", MsgType: string(event.MsgImage), MediaMXC: "mxc://example.org/media"}
	target := messageMenuTarget{Message: func() *state.Message { return msg }, Kind: messageMenuAuto}
	check := func(content string, hasTranslate bool) {
		t.Helper()
		want := "content:" + content
		if target.Kind != messageMenuAttachmentPane {
			trans := ""
			if hasTranslate {
				trans = " translate"
			}
			want = "interact:reply|reply-in-thread forward|select / content:" + content + trans + " more(copy-message-link,pin,report)"
		}
		if got := menuLayout(a.buildMessageMenuSections(target)); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check("copy-image|download media(view-media,save-as,copy-filename)", true)
	msg.MediaFilename = msg.Body
	check("copy-image|download media(view-media,save-as,copy-filename)", false)
	msg.Body = "a separate caption"
	check("copy-image|download media(view-media,save-as,copy-filename,copy-text)", true)
	target.Kind = messageMenuAttachmentPane
	check("copy-image|download media(view-media,save-as,copy-filename)", false)
	msg.MsgType = string(event.MsgVideo)
	check("download media(view-media,save-as,copy-filename)", false)
	target.Kind = messageMenuAuto
	check("download media(view-media,save-as,copy-filename,copy-text)", true)
	msg.MsgType = string(event.MsgFile)
	check("download|copy-filename save-as copy-text", true)
	msg.Body = msg.MediaFilename
	check("download|copy-filename save-as", false)
	msg.MsgType = string(event.MsgAudio)
	target.Kind = messageMenuAttachmentPane
	check("download|copy-filename save-as", false)
	target.OnJumpToMessage = func(*core.Scope) {}
	check("download|copy-filename save-as jump", false)
	msg.Location = &state.Location{Latitude: 1, Longitude: 2}
	msg.MediaMXC = ""
	msg.MsgType = string(event.MsgLocation)
	target.Kind = messageMenuAuto
	target.OnJumpToMessage = nil
	check("open-map|copy-coordinates", true)
}

func TestMessageMenuStickerPackAndGalleryProjection(t *testing.T) {
	a := newMenuTestApp(t, loggedInStoreForI18nTest())
	msg := &state.Message{IsSticker: true, MediaMXC: "mxc://example.org/sticker", Body: "sticker"}
	details := matrix.ReactionDetails{InPersonal: true}
	sections := a.buildMessageMenuSections(messageMenuTarget{
		Kind:           messageMenuAuto,
		Message:        func() *state.Message { return msg },
		StickerDetails: func() matrix.ReactionDetails { return details },
	})
	check := func(pack string) {
		t.Helper()
		want := "interact:reply / content:copy-image|download " + pack + "media(view-media,save-as)"
		if got := menuLayout(sections); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	check("")
	details.InPersonal = false
	check("save-sticker ")
	details.SourcePack = &matrix.ImageSourcePackRef{RoomID: "!pack:example.org", Shortcode: "cat"}
	check("sticker-pack(save-sticker,subscribe-pack,open-pack-room) ")
	details.InPersonal = true
	details.Subscribed = true
	check("open-pack-room ")

	// Gallery item projection keeps parent event actions while targeting the projected media.
	parent := &state.Message{
		RoomID:  "!room:example.org",
		EventID: "$gal1",
		Sender:  "@alice:example.org",
		MsgType: "dm.filament.gallery",
		Body:    "Trip photos",
		Gallery: []state.MediaItem{
			{Type: event.MsgImage, Body: "one.png", Filename: "one.png", MXC: "mxc://example.org/one"},
			{Type: event.MsgFile, Body: "notes.pdf", Filename: "notes.pdf", MXC: "mxc://example.org/two"},
		},
	}
	item := attachment{parent: parent, index: 0}
	galSections := a.buildMessageMenuSections(messageMenuTarget{
		Kind:    messageMenuMedia,
		Message: func() *state.Message { return parent },
		Media:   func() *state.Message { return item.message() },
	})
	wantGal := "interact:reply|reply-in-thread forward|select edit / content:copy-image|download media(view-media,save-as,copy-filename) translate more(copy-message-link,pin) / danger:delete"
	if got := menuLayout(galSections); got != wantGal {
		t.Errorf("gallery media item: got %q, want %q", got, wantGal)
	}
	// Outer gallery row stays messageMenuText even under messageMenuAuto.
	outerGal := a.buildMessageMenuSections(messageMenuTarget{
		Kind:    messageMenuAuto,
		Message: func() *state.Message { return parent },
	})
	wantOuter := "interact:reply|reply-in-thread forward|select edit / content:copy-text translate more(copy-message-link,pin) / danger:delete"
	if got := menuLayout(outerGal); got != wantOuter {
		t.Errorf("gallery outer row: got %q, want %q", got, wantOuter)
	}
}
