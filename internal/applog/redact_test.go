// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"regexp"
	"strings"
	"testing"
)

func TestRedactorText(t *testing.T) {
	const v12Room = "!AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde"
	const eventID = "$AbCdEfGhIjKlMnOpQrStUvWxYz0123456789_-abcde"
	tests := []struct {
		name string
		in   string
		gone []string
		kept []string
	}{
		{"user room alias event", `{"sender":"@alice:example.org","room_id":"!abc:example.org","alias":"#chat:example.org","event_id":"$old:example.org"}`,
			[]string{"alice", "abc", "chat", "old", "example.org"}, []string{`"sender":"@u-`, `"room_id":"!r-`, `"alias":"#a-`, `"event_id":"$e-`}},
		{"opaque ids", `{"room_id":"` + v12Room + `","event_id":"` + eventID + `"}`,
			[]string{v12Room[1:], eventID[1:]}, []string{"!r-", "$e-"}},
		{"server field", `{"server":"example.org","message":"x"}`,
			[]string{"example.org"}, []string{`"server":"s-`}},
		{"error url with encoded ids", `{"error":"Get \"https://matrix.example.org:8448/_matrix/client/v3/rooms/%21abc%3Aexample.org/members?at=%24` + eventID[1:] + `\": EOF"}`,
			[]string{"example.org", "abc", eventID[1:]}, []string{"https://s-", "%21r-", "%3As-", "%24e-"}},
		{"mxc", `{"url":"mxc://example.org/MediaId123"}`,
			[]string{"example.org", "MediaId123"}, []string{"mxc://s-"}},
		{"public server", `{"sender":"@bob:matrix.org","url":"https://matrix-client.matrix.org/x"}`,
			[]string{"bob"}, []string{":matrix.org", "https://matrix-client.matrix.org/"}},
		{"plain text", "panic: index out of range [3] with length 2\ngoroutine 1 [running]:",
			nil, []string{"panic: index out of range [3] with length 2\ngoroutine 1 [running]:"}},
	}
	r := newRedactor("")
	// Aliases are hex, so under a random key one may spell a removed name such
	// as abc.
	r.key = []byte("test")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := r.text(tt.in)
			for _, s := range tt.gone {
				if strings.Contains(got, s) {
					t.Errorf("text(%q) = %q, still contains %q", tt.in, got, s)
				}
			}
			for _, s := range tt.kept {
				if !strings.Contains(got, s) {
					t.Errorf("text(%q) = %q, want it to contain %q", tt.in, got, s)
				}
			}
		})
	}
}

func TestRedactorAliasesCorrelate(t *testing.T) {
	r := newRedactor("")
	alias := regexp.MustCompile(`[urs]-[0-9a-f]{8}`)
	a := alias.FindAllString(r.text("@alice:example.org in !abc:example.org"), -1)
	b := alias.FindAllString(r.text(`{"user_id":"@alice:example.org","server":"example.org"}`), -1)
	if len(a) != 4 || len(b) != 3 || a[0] != b[0] || a[1] != b[1] || a[1] != b[2] || a[1] != a[3] {
		t.Fatalf("aliases do not correlate within one redactor: %v %v", a, b)
	}
	if other := newRedactor("").text("@alice:example.org"); strings.Contains(other, a[0]) {
		t.Fatalf("separate redactors share alias %s", a[0])
	}
}

func TestRedactorHome(t *testing.T) {
	tests := []struct{ home, in, want string }{
		{"/home/alice", `{"path":"/home/alice/.local/state/crychic.moe/x.log"}`, `{"path":"~/.local/state/crychic.moe/x.log"}`},
		{"/home/alice", `{"dir":"/home/alice"}`, `{"dir":"~"}`},
		{"/home/alice", "/home/alicebob/x", "/home/alicebob/x"},
		{"/Users/alice/", "open /Users/alice/Library/Logs: denied", "open ~/Library/Logs: denied"},
		{`C:\Users\Alice`, `{"path":"C:\\Users\\Alice\\AppData\\x.log"}`, `{"path":"~\\AppData\\x.log"}`},
		{`C:\Users\Alice`, `open c:\users\alice\x: denied`, `open ~\x: denied`},
		{`C:\Users\Alice`, "C:/Users/Alice/x", "~/x"},
	}
	for _, tt := range tests {
		if got := newRedactor(tt.home).text(tt.in); got != tt.want {
			t.Errorf("home %q: text(%q) = %q, want %q", tt.home, tt.in, got, tt.want)
		}
	}
}
