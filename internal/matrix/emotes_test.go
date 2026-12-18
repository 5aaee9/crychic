// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseImagePack(t *testing.T) {
	t.Parallel()
	raw := jsontext.Value(`{
		"pack": {
			"display_name": "Pony Emotes",
			"usage": ["emoticon", "sticker"]
		},
		"images": {
			"sticker_only": {
				"url": "mxc://example.org/sticker1",
				"usage": ["sticker"]
			},
			"blobcat": {
				"url": "mxc://example.org/blobcat",
				"body": "Blob Cat",
				"fi.mau.msc4389.order": 2
			},
			"party": {
				"url": "mxc://example.org/party",
				"fi.mau.msc4389.order": 1
			},
			"invalid_url": {
				"url": "https://example.org/not-mxc.png"
			}
		}
	}`)

	pack := ParseImagePackForUsage(raw, "room:test", "Fallback", "emoticon")
	if pack == nil {
		t.Fatal("expected parsed pack, got nil")
	}
	if pack.Name != "Pony Emotes" {
		t.Fatalf("expected name %q, got %q", "Pony Emotes", pack.Name)
	}
	if len(pack.Emojis) != 2 {
		t.Fatalf("expected 2 emoticons (excluding sticker-only and non-mxc), got %d: %+v", len(pack.Emojis), pack.Emojis)
	}
	if pack.Emojis[0].Shortcode != "party" || pack.Emojis[0].URL != "mxc://example.org/party" {
		t.Fatalf("expected ordered first emoji 'party', got %+v", pack.Emojis[0])
	}
	if pack.Emojis[1].Shortcode != "blobcat" || pack.Emojis[1].Body != "Blob Cat" {
		t.Fatalf("expected second emoji 'blobcat', got %+v", pack.Emojis[1])
	}
	if pack.AvatarMXC != "mxc://example.org/party" {
		t.Fatalf("expected fallback avatar to first emoji, got %q", pack.AvatarMXC)
	}
}

func TestParseImagePackFallbackNameAndEmpty(t *testing.T) {
	t.Parallel()
	if p := ParseImagePackForUsage(jsontext.Value(`{"images":{}}`), "id", "Fallback", "emoticon"); p != nil {
		t.Fatalf("expected nil for empty pack, got %+v", p)
	}
	if p := ParseImagePackForUsage(jsontext.Value(`not json`), "id", "Fallback", "emoticon"); p != nil {
		t.Fatalf("expected nil for invalid JSON, got %+v", p)
	}
	raw := jsontext.Value(`{
		"images": {
			"smile": {"url": "mxc://example.org/smile"}
		}
	}`)
	pack := ParseImagePackForUsage(raw, "user", "Personal", "emoticon")
	if pack == nil || pack.Name != "Personal" || len(pack.Emojis) != 1 {
		t.Fatalf("unexpected pack: %+v", pack)
	}
}

func TestParseImagePackRooms(t *testing.T) {
	t.Parallel()
	raw := jsontext.Value(`{
		"rooms": {
			"!roomA:example.org": {"": {}, "extra": {}},
			"!roomB:example.org": {"pack1": {}}
		}
	}`)
	rooms := ParseImagePackRooms(raw)
	if len(rooms) != 2 {
		t.Fatalf("expected 2 rooms, got %d", len(rooms))
	}
	gotA := rooms[id.RoomID("!roomA:example.org")]
	if len(gotA) != 2 || gotA[0] != "" || gotA[1] != "extra" {
		t.Fatalf("unexpected keys for roomA: %+v", gotA)
	}
}

func TestBuildTextContentWithEmotes(t *testing.T) {
	t.Parallel()
	packs := []state.CustomEmojiPack{
		{
			ID:   "room:test",
			Name: "Cats",
			Emojis: []state.CustomEmoji{
				{Shortcode: "blobcat", Body: "Blob Cat", URL: "mxc://example.org/blobcat"},
				{Shortcode: "szm_loser", Body: "szm_loser", URL: "mxc://example.org/szm_loser"},
				{Shortcode: "szm_winner", Body: "szm_winner", URL: "mxc://example.org/szm_winner"},
			},
		},
	}

	// Plain text containing a custom emoji becomes org.matrix.custom.html with data-mx-emoticon.
	c := BuildTextContentFull("hello :blobcat:!", true, packs, nil)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format, got %q", c.Format)
	}
	if c.Body != "hello :blobcat:!" {
		t.Fatalf("expected plain body preserved, got %q", c.Body)
	}
	if !strings.Contains(c.FormattedBody, `<img data-mx-emoticon height="32" src="mxc://example.org/blobcat" alt="Blob Cat" title="blobcat"/>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}

	// Multiple shortcodes containing underscores must NOT be mangled into <em> by Markdown.
	multi := BuildTextContentFull(":szm_loser: :szm_winner:", true, packs, nil)
	if multi.Format != event.FormatHTML || strings.Contains(multi.FormattedBody, "<em>") {
		t.Fatalf("underscore shortcodes were mangled by Markdown: %q", multi.FormattedBody)
	}
	if strings.Count(multi.FormattedBody, "data-mx-emoticon") != 2 {
		t.Fatalf("expected 2 expanded underscore emoticons, got %q", multi.FormattedBody)
	}

	// Inline code must NOT expand shortcodes.
	code := BuildTextContentFull("use `:blobcat:` and :blobcat:", true, packs, nil)
	if !strings.Contains(code.FormattedBody, "<code>:blobcat:</code>") {
		t.Fatalf("expected inline code untouched, got %q", code.FormattedBody)
	}
	if strings.Count(code.FormattedBody, "data-mx-emoticon") != 1 {
		t.Fatalf("expected exactly 1 expanded emoticon outside code, got %q", code.FormattedBody)
	}

	// Unformatted send (Ctrl+Enter) must NOT expand shortcodes.
	raw := BuildTextContentFull(":blobcat:", false, packs, nil)
	if raw.Format != "" || raw.FormattedBody != "" || raw.Body != ":blobcat:" {
		t.Fatalf("expected unformatted send untouched, got %+v", raw)
	}

	// Identical shortcodes across different packs disambiguate via pack-qualified names.
	dupPacks := []state.CustomEmojiPack{
		{
			ID:   "p1",
			Name: "cats",
			Emojis: []state.CustomEmoji{
				{Shortcode: "11", Body: "Cat 11", URL: "mxc://example.org/cats11"},
			},
		},
		{
			ID:   "p2",
			Name: "suzume",
			Emojis: []state.CustomEmoji{
				{Shortcode: "11", Body: "Suzume 11", URL: "mxc://example.org/suzume11"},
			},
		},
	}
	if got := NewEmoteIndex(dupPacks).TokenFor(dupPacks[1], dupPacks[1].Emojis[0]); got != "11/suzume" {
		t.Fatalf("TokenFor = %q, want %q", got, "11/suzume")
	}
	// Drafts from before pack-qualified tokens used Pack_shortcode.
	disambig := BuildTextContentFull(":cats_11: :suzume_11:", true, dupPacks, nil)
	if !strings.Contains(disambig.FormattedBody, `src="mxc://example.org/cats11"`) ||
		!strings.Contains(disambig.FormattedBody, `src="mxc://example.org/suzume11"`) {
		t.Fatalf("expected pack-qualified shortcodes to resolve independently, got %q", disambig.FormattedBody)
	}
}

func TestParseImageSourcePackMSC4459(t *testing.T) {
	t.Parallel()
	stable := jsontext.Value(`{
		"m.relates_to": {"rel_type": "m.annotation", "event_id": "$e1", "key": "mxc://example.org/cat"},
		"m.image_source_packs": {
			"mxc://example.org/cat": {
				"room_id": "!pack:example.org",
				"via": ["example.org"],
				"state_key": "cats",
				"shortcode": "blobcat"
			}
		}
	}`)
	ref := ParseImageSourcePack(stable, "mxc://example.org/cat")
	if ref == nil || ref.RoomID != "!pack:example.org" || ref.StateKey != "cats" || ref.Shortcode != "blobcat" || len(ref.Via) != 1 {
		t.Fatalf("unexpected stable MSC4459 ref: %+v", ref)
	}

	unstable := jsontext.Value(`{
		"com.beeper.msc4459.image_source_packs": {
			"mxc://example.org/dog": {
				"room_id": "!dogs:example.org",
				"state_key": "",
				"shortcode": "goodboy"
			}
		}
	}`)
	ref2 := ParseImageSourcePack(unstable, "mxc://example.org/dog")
	if ref2 == nil || ref2.RoomID != "!dogs:example.org" || ref2.Shortcode != "goodboy" {
		t.Fatalf("unexpected unstable MSC4459 ref: %+v", ref2)
	}

	if got := SanitizeEmojiShortcode(" :blob cat: "); got != "blob_cat" {
		t.Fatalf("SanitizeEmojiShortcode = %q, want blob_cat", got)
	}
}

func TestParseStickerPack(t *testing.T) {
	t.Parallel()
	raw := jsontext.Value(`{
		"pack": {"display_name": "Cat Stickers", "usage": ["sticker"]},
		"images": {
			"wave": {
				"url": "mxc://example.org/wave",
				"body": "Waving Cat",
				"info": {"mimetype": "image/webp", "w": 512, "h": 512, "size": 24576}
			},
			"emote_only": {
				"url": "mxc://example.org/emote",
				"usage": ["emoticon"]
			}
		}
	}`)
	sp := ParseImagePackForUsage(raw, "pack:cats", "Fallback", "sticker")
	if sp == nil || sp.Name != "Cat Stickers" || len(sp.Emojis) != 1 {
		t.Fatalf("unexpected sticker pack: %+v", sp)
	}
	if sp.Emojis[0].Shortcode != "wave" || sp.Emojis[0].MIME != "image/webp" || sp.Emojis[0].Width != 512 {
		t.Fatalf("unexpected sticker metadata: %+v", sp.Emojis[0])
	}
	if ep := ParseImagePackForUsage(raw, "pack:cats", "Fallback", "emoticon"); ep == nil || len(ep.Emojis) != 1 || ep.Emojis[0].Shortcode != "emote_only" {
		t.Fatalf("expected ParseImagePack to only include emoticon-usage entries, got %+v", ep)
	}
	if all := ParseImagePackForUsage(raw, "pack:cats", "Fallback", ""); all == nil || len(all.Emojis) != 2 {
		t.Fatalf("expected ParseImagePackForUsage with empty usage to include all entries, got %+v", all)
	}

	rawWithAvatar := jsontext.Value(`{
		"pack": {
			"display_name": "Featured Pack",
			"avatar_url": "mxc://example.org/featured",
			"usage": ["sticker"]
		},
		"images": {
			"wave": {"url": "mxc://example.org/wave"}
		}
	}`)
	if ap := ParseImagePackForUsage(rawWithAvatar, "pack:featured", "Fallback", ""); ap == nil || ap.AvatarMXC != "mxc://example.org/featured" {
		t.Fatalf("expected pack.avatar_url to take precedence, got %+v", ap)
	}
}
func TestBuildTextContentWithDefaultEmojiShortcodes(t *testing.T) {
	t.Parallel()
	// Plain text with default shortcodes stays plain m.text (no forced HTML).
	plainCases := []struct {
		in   string
		want string
	}{
		{":wave:", "👋"},
		{"hello :wave:!", "hello 👋!"},
		{"hello :WAVE: :+1: :thumbsup: :thumbs_up: :flag-us:", "hello 👋 👍 👍 👍 🇺🇸"},
		{":wave_tone3:", "👋🏽"},
		{":wave::fire:", "👋🔥"},
		{"你好:wave:世界", "你好👋世界"},
		{"(:wave:)", "(👋)"},
		// Non-shortcode CLDR keywords and identifier/URL/time colons stay untouched.
		{":hello:", ":hello:"},
		{"foo:id:bar", "foo:id:bar"},
		{"12:100:00", "12:100:00"},
		{"std::a:b", "std::a:b"},
		{"https://example.org/:id:", "https://example.org/:id:"},
		{"::wave:", "::wave:"},
		{":wave:bar", ":wave:bar"},
	}
	for _, tc := range plainCases {
		c := BuildTextContentFull(tc.in, true, nil, nil)
		if c.Body != tc.want {
			t.Errorf("BuildTextContentFull(%q).Body = %q, want %q", tc.in, c.Body, tc.want)
		}
		if c.Format != "" || c.FormattedBody != "" {
			t.Errorf("BuildTextContentFull(%q) unexpectedly forced HTML: format=%q body=%q", tc.in, c.Format, c.FormattedBody)
		}
	}

	// Markdown + default emoji updates both Body and FormattedBody.
	md := BuildTextContentFull("**hi** :wave:", true, nil, nil)
	if md.Body != "**hi** 👋" || md.Format != event.FormatHTML || !strings.Contains(md.FormattedBody, "<strong>hi</strong> 👋") {
		t.Fatalf("unexpected markdown+emoji result: %+v", md)
	}

	// Inline code and fenced code blocks do not expand default shortcodes.
	inlineCode := BuildTextContentFull("use `:wave:` and :wave:", true, nil, nil)
	if inlineCode.Body != "use `:wave:` and 👋" {
		t.Fatalf("inline code body = %q", inlineCode.Body)
	}
	if !strings.Contains(inlineCode.FormattedBody, "<code>:wave:</code> and 👋") {
		t.Fatalf("inline code formatted = %q", inlineCode.FormattedBody)
	}
	fenced := BuildTextContentFull("```\n:wave:\n```\n:wave:", true, nil, nil)
	if !strings.Contains(fenced.Body, "```\n:wave:\n```\n👋") {
		t.Fatalf("fenced code body = %q", fenced.Body)
	}
	if !strings.Contains(fenced.FormattedBody, "<code>:wave:\n</code>") {
		t.Fatalf("fenced code formatted = %q", fenced.FormattedBody)
	}

	// Unformatted send (Ctrl+Enter / /plain) leaves default shortcodes untouched.
	raw := BuildTextContentFull(":wave:", false, nil, nil)
	if raw.Body != ":wave:" || raw.Format != "" || raw.FormattedBody != "" {
		t.Fatalf("unformatted send = %+v", raw)
	}

	// Custom emoji packs take precedence over default shortcodes, and adjacent mixed emojis both expand.
	packs := []state.CustomEmojiPack{{
		ID:   "room:test",
		Name: "Cats",
		Emojis: []state.CustomEmoji{
			{Shortcode: "wave", Body: "Custom Wave", URL: "mxc://example.org/custom_wave"},
			{Shortcode: "blobcat", Body: "Blob Cat", URL: "mxc://example.org/blobcat"},
		},
	}}
	override := BuildTextContentFull(":wave: :blobcat::fire:", true, packs, nil)
	if override.Body != ":wave: :blobcat:🔥" {
		t.Fatalf("override body = %q, want %q", override.Body, ":wave: :blobcat:🔥")
	}
	if override.Format != event.FormatHTML ||
		!strings.Contains(override.FormattedBody, `src="mxc://example.org/custom_wave"`) ||
		!strings.Contains(override.FormattedBody, `src="mxc://example.org/blobcat"`) ||
		!strings.HasSuffix(override.FormattedBody, "🔥") {
		t.Fatalf("override formatted = %q", override.FormattedBody)
	}

	// Matrix user/room mentions containing colons are not mangled by shortcodes.
	mention := BuildTextContentFull("@alice:us:8448 #room:us:8448 :wave:", true, nil, nil)
	if mention.Body != "@alice:us:8448 #room:us:8448 👋" {
		t.Fatalf("mention body = %q", mention.Body)
	}
}
