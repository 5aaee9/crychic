// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/mxrich"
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
		prefsStore: configtest.PrefsStore(t, t.TempDir(), config.Preferences{RecentReactions: []string{"mxc://example.org/cat", "🚀"}}),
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

func TestUpsertRecentReactionIgnoresInvalidKeys(t *testing.T) {
	base := []string{"👍"}
	for _, key := range []string{"测", "LGTM", "! ...", "hello\nworld", "1", "©", "#", "", "mxc://"} {
		if got := upsertRecentReaction(base, key, 9); !slices.Equal(got, base) {
			t.Errorf("upsertRecentReaction(%q) = %q, want unchanged", key, got)
		}
	}
	for _, key := range []string{"mxc://example.org/cat", "🚀", "👍🏽", "👨‍👩‍👧", "🇦🇺"} {
		if got := upsertRecentReaction(nil, key, 9); !slices.Equal(got, []string{key}) {
			t.Errorf("upsertRecentReaction(%q) = %q, want [%q]", key, got, key)
		}
	}
}

func TestSentDraftEmojisExpandsDefaultShortcodes(t *testing.T) {
	packs := []state.CustomEmojiPack{{
		ID:   "room:test",
		Name: "Cats",
		Emojis: []state.CustomEmoji{
			{Shortcode: "fire", Body: "Custom Fire", URL: "mxc://example.org/fire"},
		},
	}}
	if got := sentDraftEmojis(mxrich.MarkdownDraft("hi :wave: :fire: `:tada:`"), true, packs); !slices.Equal(got, []string{"👋"}) {
		t.Fatalf("formatted sentDraftEmojis = %q, want [👋]", got)
	}
	if got := sentDraftEmojis(mxrich.MarkdownDraft("hi :wave:"), false, nil); len(got) != 0 {
		t.Fatalf("unformatted sentDraftEmojis = %q, want empty", got)
	}
}
