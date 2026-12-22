// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"testing"

	"maunium.net/go/mautrix/id"
)

func TestMemberLabel(t *testing.T) {
	t.Parallel()
	const uid = id.UserID("@alice:example.org")
	cases := []struct {
		name   string
		raw    string
		others int
		want   string
	}{
		{"unique", "Alice", 0, "Alice"},
		{"clash", "Alice", 1, "Alice (@alice:example.org)"},
		{"no name", "", 0, "@alice:example.org"},
		{"only blanks", " \u200b\u2800 ", 0, "@alice:example.org"},
		{"own user ID", "@alice:example.org", 0, "@alice:example.org"},
		{"looks like another user ID", "@bob:example.org", 0, "@bob:example.org (@alice:example.org)"},
		{"fullwidth user ID", "＠bob：example.org", 0, "＠bob：example.org (@alice:example.org)"},
		{"override is dropped", "\u202eecilA", 0, "ecilA (@alice:example.org)"},
		{"isolate is dropped", "\u2067Alice\u2069", 0, "Alice (@alice:example.org)"},
		{"mark keeps name", "Alice\u200f", 0, "Alice\u200f (@alice:example.org)"},
		{"email is no user ID", "alice@example.org", 0, "alice@example.org"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := memberLabel(uid, c.raw, c.others); got != c.want {
				t.Fatalf("memberLabel(%q, %d) = %q, want %q", c.raw, c.others, got, c.want)
			}
		})
	}
}

func TestMemberNameKeyFoldsLookAlikes(t *testing.T) {
	t.Parallel()
	same := []string{"Alice", "alice", "ALICE", "Alicé", "Ａｌｉｃｅ", "Al\u200bice", " Alice ", "A l i c e", "Alice\u202e"}
	for _, name := range same {
		if got := memberNameKey(name); got != memberNameKey("Alice") {
			t.Errorf("memberNameKey(%q) = %q, want it to match Alice", name, got)
		}
	}
	for _, name := range []string{"Alicia", "Bob", "爱丽丝"} {
		if memberNameKey(name) == memberNameKey("Alice") {
			t.Errorf("memberNameKey(%q) matches Alice", name)
		}
	}
	if memberNameKey("爱丽丝") == "" {
		t.Error("a Chinese name folds to nothing")
	}
}
