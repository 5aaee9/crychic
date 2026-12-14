// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func TestExtractBannerFromProfile(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]any
		want  id.ContentURIString
	}{
		{"none", nil, ""},
		{"stable", map[string]any{"m.banner_url": "mxc://a.org/x"}, "mxc://a.org/x"},
		{"unstable", map[string]any{"chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/y"},
		{"stable wins", map[string]any{"m.banner_url": "mxc://a.org/x", "chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/x"},
		{"invalid stable falls back", map[string]any{"m.banner_url": "https://a.org/x.png", "chat.commet.profile_banner": "mxc://a.org/y"}, "mxc://a.org/y"},
		{"not mxc", map[string]any{"m.banner_url": "https://a.org/x.png"}, ""},
		{"not string", map[string]any{"m.banner_url": 5}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := extractBannerFromProfile(&mautrix.RespUserProfile{Extra: c.extra})
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	if got := extractBannerFromProfile(nil); got != "" {
		t.Fatalf("nil profile: got %q", got)
	}
}

func TestRoomBannerFromContent(t *testing.T) {
	cases := []struct {
		raw  string
		want id.ContentURIString
	}{
		{`{"url":"mxc://a.org/b","info":{"mimetype":"image/jpeg"}}`, "mxc://a.org/b"},
		{`{}`, ""},
		{`{"url":"https://a.org/b.png"}`, ""},
		{`not json`, ""},
	}
	for _, c := range cases {
		if got := roomBannerFromContent(json.RawMessage(c.raw)); got != c.want {
			t.Errorf("%s: got %q, want %q", c.raw, got, c.want)
		}
	}
}
