// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mxlink

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	t.Parallel()
	cases := []struct {
		url  string
		want Link
		ok   bool
	}{
		{"https://matrix.to/#/@alice:example.org", Link{User: "@alice:example.org"}, true},
		{"https://matrix.to/#/%40bob_1:example.org?via=example.org", Link{User: "@bob_1:example.org", Via: []string{"example.org"}}, true},
		{"matrix:u/carol:example.org", Link{User: "@carol:example.org"}, true},
		{"https://matrix.to/#/#general:example.org", Link{Room: "#general:example.org"}, true},
		{"https://matrix.to/#/%23my_space%3Afoo.bar?via=foo.bar", Link{Room: "#my_space:foo.bar", Via: []string{"foo.bar"}}, true},
		{"https://matrix.to/#/!room123:example.org", Link{Room: "!room123:example.org"}, true},
		{"https://matrix.to/#/%21room123%3Aexample.org?via=example.org", Link{Room: "!room123:example.org", Via: []string{"example.org"}}, true},
		{"https://link.sable.moe/#/%23features%3Asable.moe", Link{Room: "#features:sable.moe"}, true},
		{"matrix:r/nixos:nixos.org", Link{Room: "#nixos:nixos.org"}, true},
		{"matrix:roomid/abc123:example.org", Link{Room: "!abc123:example.org"}, true},
		// Room v12 IDs have no server part.
		{
			"matrix:roomid/slYdfZRZ_R-1dzELMhnXmCnawnjMs0Me9WpYl7HK7Zs/e/f16KMWXhyCskUOIapk5z3M5LiZ0YevGPE0k3ZBnvD_Q?via=unredacted.org&via=mat.stelpolva.moe",
			Link{Room: "!slYdfZRZ_R-1dzELMhnXmCnawnjMs0Me9WpYl7HK7Zs", Event: "$f16KMWXhyCskUOIapk5z3M5LiZ0YevGPE0k3ZBnvD_Q", Via: []string{"unredacted.org", "mat.stelpolva.moe"}},
			true,
		},
		{"https://matrix.to/#/!room123:example.org/$event1?via=example.org", Link{Room: "!room123:example.org", Event: "$event1", Via: []string{"example.org"}}, true},
		{"https://link.sable.moe/#/!room:example.org/$event", Link{Room: "!room:example.org", Event: "$event"}, true},
		{"matrix:r/nixos:nixos.org/e/event1", Link{Room: "#nixos:nixos.org", Event: "$event1"}, true},
		{"matrix:u/alice:example.org/e/event1", Link{}, false},
		{"matrix:roomid/abc:example.org/x/event1", Link{}, false},
		{"https://matrix.to/#/@alice:example.org/$event1", Link{}, false},
		{"https://matrix.to/#/#nohost", Link{}, false},
		{"https://link.sable.moe.evil/#/!room:example.org", Link{}, false},
		{"https://evilmatrix.to/#/!room:example.org", Link{}, false},
		{"https://example.org/#/@alice:example.org", Link{}, false},
		{"https://example.org/#section:1", Link{}, false},
	}
	for _, tc := range cases {
		got, ok := Parse(tc.url)
		if ok != tc.ok || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Parse(%q) = (%+v, %v), want (%+v, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSplitBareRefsURIs(t *testing.T) {
	t.Parallel()
	segs := SplitBareRefs("See matrix:r/nixos-zhcn:nichi.co, (matrix:u/alice:example.org) and matrix:roomid/abc:example.org?via=example.org. Jump matrix:roomid/abc:example.org/e/evt. Not matrix:roomid/abc:example.org/x/evt or xmatrix:r/x:y")
	var got []string
	var text strings.Builder
	for _, s := range segs {
		text.WriteString(s.Text)
		switch {
		case s.User != "":
			got = append(got, "user "+string(s.User)+" "+s.Text)
		case s.Event != "":
			got = append(got, "event "+s.Room+" "+string(s.Event)+" "+s.Text)
		case s.Room != "":
			got = append(got, "room "+s.Room+" "+s.Text)
		}
	}
	want := []string{
		"room #nixos-zhcn:nichi.co matrix:r/nixos-zhcn:nichi.co",
		"user @alice:example.org matrix:u/alice:example.org",
		"room !abc:example.org matrix:roomid/abc:example.org?via=example.org",
		"event !abc:example.org $evt matrix:roomid/abc:example.org/e/evt",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("unexpected matrix refs:\n got %q\nwant %q", got, want)
	}
	if !strings.HasSuffix(text.String(), "Not matrix:roomid/abc:example.org/x/evt or xmatrix:r/x:y") {
		t.Fatalf("invalid URIs must stay plain text, got %q", text.String())
	}
}

func TestSplitBareUserIDs(t *testing.T) {
	t.Parallel()
	segs := SplitBareRefs("ask @alice_b:example.org, (@bob:example.org:8448). Not mail@x:y or a@")
	var users []string
	var text strings.Builder
	for _, s := range segs {
		text.WriteString(s.Text)
		if s.User != "" {
			users = append(users, string(s.User))
		}
	}
	if want := []string{"@alice_b:example.org", "@bob:example.org:8448"}; strings.Join(users, " ") != strings.Join(want, " ") {
		t.Fatalf("users = %q, want %q", users, want)
	}
	if text.String() != "ask @alice_b:example.org, (@bob:example.org:8448). Not mail@x:y or a@" {
		t.Fatalf("segments lost text: %q", text.String())
	}
}
