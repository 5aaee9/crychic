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
	"crychic/internal/state"
)

func TestMessageLinks(t *testing.T) {
	text := string(event.MsgText)
	cases := []struct {
		name string
		msg  state.Message
		want []string
	}{
		{
			name: "plain body keeps order and drops repeats",
			msg:  state.Message{MsgType: text, Body: "https://a.example/x then http://b.example and https://a.example/x."},
			want: []string{"https://a.example/x", "http://b.example"},
		},
		{
			name: "html anchor with other text, bare url and nested formatting",
			msg: state.Message{MsgType: string(event.MsgNotice), Body: "docs",
				FormattedBody: `<a href="https://docs.example/p">docs</a> and https://bare.example <strong><a href="https://bold.example">b</a></strong>`},
			want: []string{"https://docs.example/p", "https://bare.example", "https://bold.example"},
		},
		{
			name: "permalinks and non-web links are left out",
			msg: state.Message{MsgType: text, Body: "x",
				FormattedBody: `<a href="https://matrix.to/#/@u:example.org">u</a> <a href="mailto:a@example.org">m</a> https://matrix.to/#/!r:example.org <a href="https://web.example">w</a>`},
			want: []string{"https://web.example"},
		},
		{
			name: "plain permalink is left out",
			msg:  state.Message{MsgType: text, Body: "https://matrix.to/#/#room:example.org"},
		},
		{
			name: "file captions are not text messages",
			msg:  state.Message{MsgType: string(event.MsgFile), Body: "https://a.example", MediaMXC: "mxc://s/f"},
		},
		{
			name: "redacted",
			msg:  state.Message{MsgType: text, Body: "https://a.example", IsRedacted: true},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := messageLinks(&c.msg); !slices.Equal(got, c.want) {
				t.Fatalf("messageLinks = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAttachmentLinksSocialPreview(t *testing.T) {
	const rid = id.RoomID("!links:example.org")
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$preview",
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  now,
				MsgType:    string(event.MsgText),
				Body:       "Read https://example.org/post",
				LinkPreview: &state.LinkPreview{
					URL:         "https://example.org/post",
					Title:       "Social Card Title",
					Description: "A helpful summary of the article",
					SiteName:    "Example Blog",
				},
			},
			{
				EventID:    "$plain",
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  now,
				MsgType:    string(event.MsgText),
				Body:       "Plain https://plain.example/page",
			},
			{
				EventID:       "$disguised",
				RoomID:        rid,
				Sender:        "@mallory:example.org",
				SenderName:    "Mallory",
				Timestamp:     now,
				MsgType:       string(event.MsgText),
				Body:          "see",
				FormattedBody: `<a href="https://evil.example/login">bank.com/login</a>`,
				LinkPreview: &state.LinkPreview{
					URL:         "https://evil.example/login",
					Title:       "Trusted Bank",
					Description: "Fake preview",
				},
			},
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	a.openRoom(rid)
	a.toggleRightPane("attachments")
	app.Settle()

	app.Press("text:Links (3)")
	app.Settle()

	if got := len(app.Query("id:attachment-link-card")); got != 3 {
		t.Fatalf("attachment-link-card count = %d, want 3", got)
	}
	requireTexts(t, app, "Social Card Title", "A helpful summary of the article", "https://plain.example/page")
	if app.Exists("text:Trusted Bank") {
		t.Fatal("disguised link should not render social preview title")
	}
}
