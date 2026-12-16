// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"strings"
	"testing"

	"crychic/internal/state"
)

func TestPreviewTextKeepsMessagesWithoutSpoilers(t *testing.T) {
	body := "see **bold** and https://example.org"
	if got := state.PreviewPlainText(body, `<b>bold</b>`); got != body {
		t.Fatalf("PreviewPlainText = %q, want body %q", got, body)
	}
}

func TestPreviewTextMasksSpoilers(t *testing.T) {
	token := state.PreviewSpoilerToken
	cases := []struct {
		name      string
		body      string
		formatted string
		want      string
	}{
		{
			name:      "plain spoiler",
			body:      "before secret after",
			formatted: `<p>before <span data-mx-spoiler="plot"><b>secret</b></span> after</p>`,
			want:      "before " + token + " after",
		},
		{
			name:      "unreasoned spoiler",
			body:      "a secret b",
			formatted: `<p>a <span data-mx-spoiler>secret</span> b</p>`,
			want:      "a " + token + " b",
		},
		{
			name:      "uppercase attribute",
			body:      "a secret b",
			formatted: `<p>a <SPAN DATA-MX-SPOILER>secret</SPAN> b</p>`,
			want:      "a " + token + " b",
		},
		{
			name:      "adjacent spoilers",
			body:      "a one two b",
			formatted: `<p>a <span data-mx-spoiler>one</span><span data-mx-spoiler>two</span> b</p>`,
			want:      "a " + token + token + " b",
		},
		{
			name:      "nested spoilers",
			body:      "a outer inner outer-end b",
			formatted: `<p>a <span data-mx-spoiler>outer <span data-mx-spoiler>inner</span> outer-end</span> b</p>`,
			want:      "a " + token + " b",
		},
		{
			name:      "details summary and content",
			body:      "hidden summary hidden body",
			formatted: `<details><summary><span data-mx-spoiler>hidden summary</span></summary><p><span data-mx-spoiler>hidden body</span></p></details>`,
			want:      token + "\n\n" + token,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := state.PreviewPlainText(tc.body, tc.formatted)
			if got != tc.want {
				t.Fatalf("PreviewPlainText = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "secret") || strings.Contains(got, "hidden") {
				t.Fatalf("spoiler text leaked: %q", got)
			}
		})
	}
}

func TestPreviewTextQuotesLiteralToken(t *testing.T) {
	token := state.PreviewSpoilerToken
	literal := "before " + token + " after"
	if got := state.ReplacePreviewTokens(state.PreviewPlainText(literal, ""), "[Spoiler]"); got != literal {
		t.Fatalf("literal token round trip = %q, want %q", got, literal)
	}
	for _, tc := range []struct {
		name      string
		formatted string
		want      string
	}{
		{
			name:      "literal before spoiler",
			formatted: `<p>` + token + ` <span data-mx-spoiler>secret</span></p>`,
			want:      token + " [Spoiler]",
		},
		{
			name:      "spoiler before literal",
			formatted: `<p><span data-mx-spoiler>secret</span> ` + token + `</p>`,
			want:      "[Spoiler] " + token,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := state.PreviewPlainText(tc.formatted, tc.formatted)
			if got := state.ReplacePreviewTokens(got, "[Spoiler]"); got != tc.want {
				t.Fatalf("localized preview = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReplyRefFromMessageMasksSpoiler(t *testing.T) {
	token := state.PreviewSpoilerToken
	msg := &state.Message{
		EventID:       "$m",
		Sender:        "@alice:example.org",
		MsgType:       "m.text",
		Body:          "before secret after",
		FormattedBody: `<p>before <span data-mx-spoiler>secret</span> after</p>`,
	}
	ref := state.ReplyRefFromMessage(msg)
	if ref.Snippet != "before "+token+" after" || strings.Contains(ref.Snippet, "secret") {
		t.Fatalf("ReplyRefFromMessage snippet = %q, want masked", ref.Snippet)
	}
}
