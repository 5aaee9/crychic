// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/event"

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
