// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestEmojisInText(t *testing.T) {
	tests := []struct {
		text string
		want []string
	}{
		{text: "hello 1 (c) © ok", want: nil},
		{text: "nice 👍 and 🔥🔥", want: []string{"👍", "🔥", "🔥"}},
		{text: "👍🏽 tone", want: []string{"👍🏽"}},
		{text: "family 👨‍👩‍👧 here", want: []string{"👨‍👩‍👧"}},
		{text: "flag 🇯🇵!", want: []string{"🇯🇵"}},
		{text: "❤️ and ❤", want: []string{"❤️", "❤️"}},
		{text: "#️⃣", want: []string{"#️⃣"}},
	}
	for _, tt := range tests {
		if got := emojisInText(tt.text); !slices.Equal(got, tt.want) {
			t.Errorf("emojisInText(%q) = %q, want %q", tt.text, got, tt.want)
		}
	}
}

func TestQuickReactionKeysMergesSyncedRecentEmoji(t *testing.T) {
	a := &App{
		store:      state.NewStore(),
		prefsStore: config.NewPrefsStore(t.TempDir(), config.Preferences{RecentReactions: []string{"mxc://example.org/cat", "🚀"}}),
	}
	a.store.WithLock(func(st *state.Store) {
		st.Account.RecentEmoji = []string{"🦀", "x-future", "🚀", "🍕"}
	})
	got := a.quickReactionKeys()
	want := []string{"mxc://example.org/cat", "🚀", "🦀", "🍕", "👍", "👎", "😄", "🎉", "😕"}
	if !slices.Equal(got, want) {
		t.Fatalf("quickReactionKeys = %q, want %q", got, want)
	}
}

func TestSentTextEmojisExpandsDefaultShortcodes(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	a := &App{
		customEmojiPacksFn: func(id.RoomID) []state.CustomEmojiPack {
			return []state.CustomEmojiPack{{
				ID:   "room:test",
				Name: "Cats",
				Emojis: []state.CustomEmoji{
					{Shortcode: "fire", Body: "Custom Fire", URL: "mxc://example.org/fire"},
				},
			}}
		},
	}
	if got := a.sentTextEmojis(rid, "hi :wave: :fire: `:tada:`", true); !slices.Equal(got, []string{"👋"}) {
		t.Fatalf("formatted sentTextEmojis = %q, want [👋]", got)
	}
	if got := a.sentTextEmojis(rid, "hi :wave:", false); len(got) != 0 {
		t.Fatalf("unformatted sentTextEmojis = %q, want empty", got)
	}
}
