// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"strings"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

func emotePack(id, name string, room id.RoomID, stateKey string, emojis ...state.CustomEmoji) state.CustomEmojiPack {
	return state.CustomEmojiPack{ID: id, Name: name, RoomID: room, StateKey: stateKey, RoomName: string(room), Emojis: emojis}
}

func emote(shortcode, url string) state.CustomEmoji {
	return state.CustomEmoji{Shortcode: shortcode, URL: id.ContentURIString(url)}
}

func candidateTokens(cands []EmoteCandidate) []string {
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.Token
	}
	return out
}

func TestEmoteIndexPlainShortcodes(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("blobcat", "mxc://example.org/blobcat")),
		// The same image under the same shortcode in a second pack is not a conflict.
		emotePack("b", "Mirror", "!mirror:example.org", "", emote("blobcat", "mxc://example.org/blobcat")),
	}
	x := NewEmoteIndex(packs)
	em, ok := x.Resolve("blobcat")
	if !ok || em.URL != "mxc://example.org/blobcat" {
		t.Fatalf("Resolve(blobcat) = %+v, %v", em, ok)
	}
	if got := x.TokenFor(packs[1], packs[1].Emojis[0]); got != "blobcat" {
		t.Fatalf("TokenFor(mirror) = %q, want blobcat", got)
	}
	if got := x.AmbiguousTokensInDraft(mxrich.MarkdownDraft("hi :blobcat:")); len(got) != 0 {
		t.Fatalf("AmbiguousTokensInDraft = %+v, want none", got)
	}
}

func TestEmoteIndexSameShortcodeInSeveralPacks(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("wave", "mxc://example.org/cat")),
		emotePack("user", "Personal", "", "", emote("wave", "mxc://example.org/mine")),
		emotePack("b", "Dog Pack!", "!dogs:example.org", "x", emote("wave", "mxc://example.org/dog")),
	}
	x := NewEmoteIndex(packs)
	if _, ok := x.Resolve("wave"); ok {
		t.Fatal("ambiguous :wave: resolved to one image")
	}
	if !x.Claims("wave") {
		t.Fatal("ambiguous :wave: is not claimed")
	}
	cands := x.Candidates("wave")
	want := []string{"wave/cats", "wave/personal", "wave/dog_pack", ""}
	if got := candidateTokens(cands); !slices.Equal(got, want) {
		t.Fatalf("candidate tokens = %v, want %v", got, want)
	}
	if cands[3].Unicode != "👋" {
		t.Fatalf("unicode candidate = %+v, want 👋", cands[3])
	}
	if cands[2].PackName != "Dog Pack!" || cands[2].RoomName != "!dogs:example.org" {
		t.Fatalf("candidate pack = %+v", cands[2])
	}
	for i, token := range want[:3] {
		em, ok := x.Resolve(token)
		if !ok || em.URL != packs[i].Emojis[0].URL {
			t.Fatalf("Resolve(%q) = %+v, %v", token, em, ok)
		}
		if got := x.TokenFor(packs[i], packs[i].Emojis[0]); got != token {
			t.Fatalf("TokenFor(%s) = %q, want %q", packs[i].Name, got, token)
		}
	}
	// The pack part ignores case, as names do when people type them.
	if em, ok := x.Resolve("wave/CATS"); !ok || em.URL != "mxc://example.org/cat" {
		t.Fatalf("Resolve(wave/CATS) = %+v, %v", em, ok)
	}
	// Shortcodes stay case-sensitive.
	if x.Claims("Wave") || x.Claims("Wave/cats") {
		t.Fatal("shortcode matched in another case")
	}
	// A recent item carries only its room and state key, or no room for the personal pack.
	recentDog := state.CustomEmojiPack{Name: "Dog Pack!", RoomID: "!dogs:example.org", StateKey: "x"}
	if got := x.TokenFor(recentDog, emote("wave", "mxc://example.org/dog")); got != "wave/dog_pack" {
		t.Fatalf("TokenFor(recent dog) = %q", got)
	}
	recentMine := state.CustomEmojiPack{Name: "Personal"}
	if got := x.TokenFor(recentMine, emote("wave", "mxc://example.org/mine")); got != "wave/personal" {
		t.Fatalf("TokenFor(recent personal) = %q", got)
	}
	if got := x.TokenFor(recentMine, emote("wave", "mxc://example.org/gone")); got != "" {
		t.Fatalf("TokenFor(missing image) = %q, want empty", got)
	}
}

func TestEmoteIndexSameShortcodeAndPackName(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!one:example.org", "", emote("wave", "mxc://example.org/one")),
		emotePack("b", "cats", "!two:example.org", "", emote("wave", "mxc://example.org/two")),
		emotePack("c", "Dogs", "!dogs:example.org", "", emote("wave", "mxc://example.org/dog")),
	}
	x := NewEmoteIndex(packs)
	if got := len(x.Candidates("wave/cats")); got != 2 {
		t.Fatalf("wave/cats candidates = %d, want 2", got)
	}
	if _, ok := x.Resolve("wave/cats"); ok {
		t.Fatal("pack name shared by two packs resolved to one image")
	}
	cands := x.Candidates("wave")
	if len(cands) != 4 || cands[3].Unicode != "👋" {
		t.Fatalf("wave candidates = %+v, want 3 packs + 👋", cands)
	}
	tokens := candidateTokens(cands[:3])
	if tokens[2] != "wave/dogs" {
		t.Fatalf("dog token = %q, want wave/dogs", tokens[2])
	}
	if tokens[0] == tokens[1] {
		t.Fatalf("same-named packs share token %q", tokens[0])
	}
	for i, token := range tokens[:2] {
		prefix, hash, ok := strings.Cut(token, "~")
		if !ok || prefix != "wave/cats" || len(hash) < emoteHashMin {
			t.Fatalf("token %q is not wave/cats~hash", token)
		}
		em, resolved := x.Resolve(token)
		if !resolved || em.URL != packs[i].Emojis[0].URL {
			t.Fatalf("Resolve(%q) = %+v, %v", token, em, resolved)
		}
		if got := x.TokenFor(packs[i], packs[i].Emojis[0]); got != token {
			t.Fatalf("TokenFor = %q, want %q", got, token)
		}
	}
	// The hash comes from the pack and image, so the token survives packs
	// being added before it.
	more := append([]state.CustomEmojiPack{emotePack("z", "Cats", "!zero:example.org", "", emote("wave", "mxc://example.org/zero"))}, packs...)
	if em, ok := NewEmoteIndex(more).Resolve(tokens[1]); !ok || em.URL != "mxc://example.org/two" {
		t.Fatalf("token %q moved to %+v, %v after a pack was added", tokens[1], em, ok)
	}
	// Too short a hash names nothing.
	if x.Claims("wave/cats~" + strings.Split(tokens[0], "~")[1][:emoteHashMin-1]) {
		t.Fatal("hash shorter than the minimum was accepted")
	}
}

func TestEmoteIndexLegacyPackPrefix(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("wave", "mxc://example.org/cat")),
		emotePack("b", "Other", "!other:example.org", "", emote("Cats_wave", "mxc://example.org/real")),
		emotePack("c", "Dogs", "!dogs:example.org", "", emote("bark", "mxc://example.org/bark")),
	}
	x := NewEmoteIndex(packs)
	// A real shortcode wins over the old Pack_shortcode form.
	if em, ok := x.Resolve("Cats_wave"); !ok || em.URL != "mxc://example.org/real" {
		t.Fatalf("Resolve(Cats_wave) = %+v, %v", em, ok)
	}
	if em, ok := x.Resolve("Dogs_bark"); !ok || em.URL != "mxc://example.org/bark" {
		t.Fatalf("Resolve(Dogs_bark) = %+v, %v", em, ok)
	}
	// The old form never makes a token longer; a shortcode that collides with
	// a standard Unicode emoji qualifies with its pack.
	if got := x.TokenFor(packs[2], packs[2].Emojis[0]); got != "bark" {
		t.Fatalf("TokenFor(dog bark) = %q, want bark", got)
	}
	if got := x.TokenFor(packs[0], packs[0].Emojis[0]); got != "wave/cats" {
		t.Fatalf("TokenFor(cat wave) = %q, want wave/cats", got)
	}
}

func TestEmoteIndexTypeableShortcodesAndSlugs(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "猫猫 Pack", "!a:example.org", "", emote("my cat", "mxc://example.org/a")),
		emotePack("b", "🐱", "!b:example.org", "", emote("my_cat", "mxc://example.org/b")),
	}
	x := NewEmoteIndex(packs)
	want := []string{"my_cat/猫猫_pack", "my_cat/pack"}
	if got := candidateTokens(x.Candidates("my_cat")); !slices.Equal(got, want) {
		t.Fatalf("tokens = %v, want %v", got, want)
	}
	em, ok := x.Resolve("my_cat/猫猫_pack")
	if !ok || em.Shortcode != "my cat" {
		t.Fatalf("Resolve(unicode slug) = %+v, %v", em, ok)
	}
}

func TestEmoteIndexAmbiguousTokensAndReplace(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("wave", "mxc://example.org/cat"), emote("blob", "mxc://example.org/blob")),
		emotePack("b", "Dogs", "!dogs:example.org", "", emote("wave", "mxc://example.org/dog"), emote("bark", "mxc://example.org/bark1")),
		emotePack("c", "Birds", "!birds:example.org", "", emote("bark", "mxc://example.org/bark2")),
	}
	x := NewEmoteIndex(packs)
	text := "`:bark:` :bark: :blob: :wave::wave: :wave/cats: :nope:\n```\n:wave:\n```"
	draft := mxrich.MarkdownDraft(text)
	got := x.AmbiguousTokensInDraft(draft)
	if len(got) != 2 || got[0].Token != "bark" || got[1].Token != "wave" || len(got[1].Candidates) != 3 || got[1].Candidates[2].Unicode != "👋" {
		t.Fatalf("AmbiguousTokensInDraft = %+v", got)
	}
	replaced := x.ReplaceEmoteCandidateInDraft(draft, "wave", EmoteCandidate{Token: "wave/dogs"})
	want := "`:bark:` :bark: :blob: :wave/dogs::wave/dogs: :wave/cats: :nope:\n```\n:wave:\n```"
	if replaced.MarkdownText() != want {
		t.Fatalf("ReplaceEmoteCandidateInDraft = %q, want %q", replaced.MarkdownText(), want)
	}
	if got := x.AmbiguousTokensInDraft(replaced); len(got) != 1 || got[0].Token != "bark" {
		t.Fatalf("after replace AmbiguousTokensInDraft = %+v", got)
	}
	if got := x.ReplaceEmoteCandidateInDraft(mxrich.MarkdownDraft("no tokens"), "wave", EmoteCandidate{Token: "wave/dogs"}); got.MarkdownText() != "no tokens" {
		t.Fatalf("ReplaceEmoteCandidateInDraft without token = %q", got.MarkdownText())
	}

	// Regression cases that the old backtick-counting scanner got wrong:
	// stray unclosed backtick, tilde fenced code block, indented code block,
	// Markdown link URL/label, and inline math.
	tricky := strings.Join([]string{
		"stray `backtick :wave:",
		"~~~",
		":wave:",
		"~~~",
		"",
		"    :wave:",
		"",
		"[click :wave:](https://example.org/:wave:) $:wave:$ **:wave:**",
	}, "\n")
	trickyDraft := mxrich.MarkdownDraft(tricky)
	if choices := x.AmbiguousTokensInDraft(trickyDraft); len(choices) != 1 || choices[0].Token != "wave" {
		t.Fatalf("tricky AmbiguousTokensInDraft = %+v, want [wave]", choices)
	}
	trickyReplaced := x.ReplaceEmoteCandidateInDraft(trickyDraft, "wave", EmoteCandidate{Token: "wave/dogs"})
	wantTricky := strings.Join([]string{
		"stray `backtick :wave/dogs:",
		"~~~",
		":wave:",
		"~~~",
		"",
		"    :wave:",
		"",
		"[click :wave:](https://example.org/:wave:) $:wave:$ **:wave/dogs:**",
	}, "\n")
	if trickyReplaced.MarkdownText() != wantTricky {
		t.Fatalf("tricky ReplaceEmoteCandidateInDraft =\n%s\nwant:\n%s", trickyReplaced.MarkdownText(), wantTricky)
	}
	if left := x.AmbiguousTokensInDraft(trickyReplaced); len(left) != 0 {
		t.Fatalf("after tricky replace, AmbiguousTokensInDraft = %+v, want none (no infinite prompt loop)", left)
	}
}

func TestBuildTextContentLeavesAmbiguousEmoteAsText(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("wave", "mxc://example.org/cat")),
		emotePack("b", "Cats", "!more:example.org", "", emote("wave", "mxc://example.org/cat2")),
	}
	// :wave: is a standard emoji too, but the packs claim it, so it is not
	// turned into 👋 or into either image.
	c := BuildTextContentFull("hi :wave:", true, packs, nil)
	if c.Body != "hi :wave:" || strings.Contains(c.FormattedBody, "data-mx-emoticon") || strings.Contains(c.Body+c.FormattedBody, "👋") {
		t.Fatalf("ambiguous emote content = %+v", c)
	}
	token := NewEmoteIndex(packs).TokenFor(packs[1], packs[1].Emojis[0])
	c = BuildTextContentFull("hi :"+token+":", true, packs, nil)
	if c.Body != "hi :wave:" || !strings.Contains(c.FormattedBody, `src="mxc://example.org/cat2"`) || !strings.Contains(c.FormattedBody, `title="wave"`) {
		t.Fatalf("hashed token content = %+v", c)
	}
}

func TestEmoteIndexUnicodeEmojiCollision(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		emotePack("a", "Cats", "!cats:example.org", "", emote("wave", "mxc://example.org/cat"), emote("blobcat", "mxc://example.org/blob")),
	}
	x := NewEmoteIndex(packs)
	if got := x.TokenFor(packs[0], packs[0].Emojis[0]); got != "wave/cats" {
		t.Fatalf("TokenFor(colliding wave) = %q, want wave/cats", got)
	}
	if got := x.TokenFor(packs[0], packs[0].Emojis[1]); got != "blobcat" {
		t.Fatalf("TokenFor(unique blobcat) = %q, want blobcat", got)
	}
	choices := x.AmbiguousTokensInDraft(mxrich.MarkdownDraft("`:wave:` :wave: :blobcat:"))
	if len(choices) != 1 || choices[0].Token != "wave" || len(choices[0].Candidates) != 2 {
		t.Fatalf("AmbiguousTokensInDraft = %+v", choices)
	}
	if choices[0].Candidates[0].Token != "wave/cats" || choices[0].Candidates[1].Unicode != "👋" {
		t.Fatalf("Candidates = %+v", choices[0].Candidates)
	}
	if got := x.ReplaceEmoteCandidateInDraft(mxrich.MarkdownDraft("`:wave:` :wave:"), "wave", choices[0].Candidates[1]); got.MarkdownText() != "`:wave:` 👋" {
		t.Fatalf("ReplaceEmoteCandidateInDraft(unicode) = %q", got.MarkdownText())
	}
	if got := x.ReplaceEmoteCandidateInDraft(mxrich.MarkdownDraft("`:wave:` :wave:"), "wave", choices[0].Candidates[0]); got.MarkdownText() != "`:wave:` :wave/cats:" {
		t.Fatalf("ReplaceEmoteCandidateInDraft(pack) = %q", got.MarkdownText())
	}
}
