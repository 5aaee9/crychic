// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"hash/fnv"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"

	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// emoteHashMin is the shortest pack hash a token carries when two packs
// share a slugified name.
const emoteHashMin = 4

// EmoteCandidate is one image or standard Unicode emoji that a :shortcode:
// token in the composer can mean, with the token (or Unicode glyph) that names
// only it.
type EmoteCandidate struct {
	Emoji    state.CustomEmoji
	Unicode  string
	PackID   string
	PackName string
	RoomName string
	Token    string
}

// EmoteChoice is a :token: in a draft that several images answer to.
type EmoteChoice struct {
	Token      string
	Candidates []EmoteCandidate
}

type emoteEntry struct {
	emoji    state.CustomEmoji
	packKey  string
	packID   string
	packName string
	roomName string
	roomID   string
	stateKey string
	code     string
	slug     string
	hash     string
}

// EmoteIndex resolves composer :shortcode: tokens against image packs.
//
// Matrix 1.19 lets several packs use the same shortcode and asks clients not
// to pick one silently. A token names one image when it is unique as a plain
// shortcode, as shortcode/pack (the pack's slugified display name), or as
// shortcode/pack~hash when two packs also share a name. Images with the same
// mxc:// URI are the same image wherever they come from.
type EmoteIndex struct {
	entries []emoteEntry
	byCode  map[string][]int
	// legacy holds the Pack_shortcode form older drafts and pickers used; it
	// answers only for tokens nothing else claims.
	legacy map[string][]int
}

// NewEmoteIndex indexes the images of packs that can be sent inline.
func NewEmoteIndex(packs []state.CustomEmojiPack) *EmoteIndex {
	x := &EmoteIndex{byCode: make(map[string][]int), legacy: make(map[string][]int)}
	for _, pack := range packs {
		key := emotePackKey(pack)
		slug := packSlug(pack.Name)
		for _, em := range pack.Emojis {
			if em.Shortcode == "" || !validPackMXC(em.URL) {
				continue
			}
			code := typeableShortcode(em.Shortcode)
			idx := len(x.entries)
			x.entries = append(x.entries, emoteEntry{
				emoji:    em,
				packKey:  key,
				packID:   pack.ID,
				packName: pack.Name,
				roomName: pack.RoomName,
				roomID:   string(pack.RoomID),
				stateKey: pack.StateKey,
				code:     code,
				slug:     slug,
				hash:     emoteHash(key, em),
			})
			x.byCode[code] = appendDistinctImage(x.entries, x.byCode[code], idx)
			if q := legacyQualifiedShortcode(pack.Name, em.Shortcode); q != "" && q != code {
				x.legacy[q] = appendDistinctImage(x.entries, x.legacy[q], idx)
			}
		}
	}
	return x
}

// appendDistinctImage adds idx unless the list already holds its image.
func appendDistinctImage(entries []emoteEntry, list []int, idx int) []int {
	for _, i := range list {
		if entries[i].emoji.URL == entries[idx].emoji.URL {
			return list
		}
	}
	return append(list, idx)
}

func emotePackKey(pack state.CustomEmojiPack) string {
	if pack.ID != "" {
		return pack.ID
	}
	if pack.RoomID != "" || pack.StateKey != "" {
		return "room:" + string(pack.RoomID) + "\x00" + pack.StateKey
	}
	return "name:" + pack.Name
}

func emoteHash(packKey string, em state.CustomEmoji) string {
	h := fnv.New64a()
	h.Write([]byte(packKey))
	h.Write([]byte{0})
	h.Write([]byte(em.Shortcode))
	h.Write([]byte{0})
	h.Write([]byte(em.URL))
	s := strconv.FormatUint(h.Sum64(), 36)
	return strings.Repeat("0", 13-len(s)) + s
}

// typeableShortcode is shortcode as it can be typed between colons: the
// characters a token cannot hold become underscores.
func typeableShortcode(shortcode string) string {
	return strings.Map(func(r rune) rune {
		if r == ':' || r == '/' || r == '`' || unicode.IsSpace(r) {
			return '_'
		}
		return r
	}, shortcode)
}

// packSlug is a pack's display name as the part of a token after "/":
// lower case letters, digits and "-", with other runs as one "_".
func packSlug(name string) string {
	var b strings.Builder
	sep := true
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
			b.WriteRune(r)
			sep = false
		} else if !sep {
			b.WriteByte('_')
			sep = true
		}
	}
	if s := strings.Trim(b.String(), "_"); s != "" {
		return s
	}
	return "pack"
}

func legacyQualifiedShortcode(packName, shortcode string) string {
	sc := SanitizeEmojiShortcode(shortcode)
	if sc == "" {
		return ""
	}
	prefix := sanitizePackShortcodePrefix(packName)
	if prefix == "" || strings.HasPrefix(strings.ToLower(sc), strings.ToLower(prefix)+"_") {
		return sc
	}
	return prefix + "_" + sc
}

func (x *EmoteIndex) lookup(token string) []int {
	if x == nil || token == "" {
		return nil
	}
	code, rest, qualified := strings.Cut(token, "/")
	if !qualified {
		if list := x.byCode[token]; len(list) > 0 {
			return list
		}
		return x.legacy[token]
	}
	slug, hash, hashed := strings.Cut(rest, "~")
	slug = strings.ToLower(slug)
	if slug == "" || (hashed && len(hash) < emoteHashMin) {
		return nil
	}
	hash = strings.ToLower(hash)
	var out []int
	for _, i := range x.byCode[code] {
		e := x.entries[i]
		if e.slug == slug && (!hashed || strings.HasPrefix(e.hash, hash)) {
			out = append(out, i)
		}
	}
	return out
}

// Claims reports whether any image answers to token.
func (x *EmoteIndex) Claims(token string) bool {
	return len(x.lookup(token)) > 0
}

// Resolve returns the image token names when exactly one does.
func (x *EmoteIndex) Resolve(token string) (state.CustomEmoji, bool) {
	list := x.lookup(token)
	if len(list) != 1 {
		return state.CustomEmoji{}, false
	}
	return x.entries[list[0]].emoji, true
}

// unicodeEmojiForShortcode returns the standard Unicode emoji glyph for an
// unqualified :shortcode: token, if one exists.
func unicodeEmojiForShortcode(token string) (string, bool) {
	if token == "" || strings.Contains(token, "/") {
		return "", false
	}
	em, ok := base.EmojiByShortcode(token)
	if !ok || em.Emoji == "" {
		return "", false
	}
	return em.Emoji, true
}

// Candidates lists the images (and matching standard Unicode emoji, if any)
// that token answers to, each with its unique token or glyph.
func (x *EmoteIndex) Candidates(token string) []EmoteCandidate {
	list := x.lookup(token)
	out := make([]EmoteCandidate, 0, len(list)+1)
	for _, i := range list {
		out = append(out, x.candidate(i))
	}
	if len(list) > 0 {
		if glyph, ok := unicodeEmojiForShortcode(token); ok {
			out = append(out, EmoteCandidate{Unicode: glyph})
		}
	}
	return out
}

func (x *EmoteIndex) candidate(i int) EmoteCandidate {
	e := x.entries[i]
	return EmoteCandidate{
		Emoji:    e.emoji,
		PackID:   e.packID,
		PackName: e.packName,
		RoomName: e.roomName,
		Token:    x.tokenOf(i),
	}
}

// tokenOf is the shortest token that names entry i and nothing else.
func (x *EmoteIndex) tokenOf(i int) string {
	e := x.entries[i]
	same := x.byCode[e.code]
	if _, hasUnicode := unicodeEmojiForShortcode(e.code); len(same) <= 1 && !hasUnicode {
		return e.code
	}
	var named []int
	for _, j := range same {
		if x.entries[j].slug == e.slug {
			named = append(named, j)
		}
	}
	token := e.code + "/" + e.slug
	if len(named) <= 1 {
		return token
	}
	for n := emoteHashMin; n < len(e.hash); n++ {
		unique := true
		for _, j := range named {
			if j != i && x.entries[j].hash[:n] == e.hash[:n] {
				unique = false
				break
			}
		}
		if unique {
			return token + "~" + e.hash[:n]
		}
	}
	return token + "~" + e.hash
}

// TokenFor returns the token that names em from pack, for inserting a picked
// image into a draft. pack may be a recent item's stand-in that carries only
// its room and state key. It returns "" when no indexed image matches.
func (x *EmoteIndex) TokenFor(pack state.CustomEmojiPack, em state.CustomEmoji) string {
	if x == nil {
		return ""
	}
	code := typeableShortcode(em.Shortcode)
	fallback := -1
	for i, e := range x.entries {
		if e.emoji.URL != em.URL || e.code != code {
			continue
		}
		if fallback < 0 {
			fallback = i
		}
		if samePack(e, pack) {
			return x.tokenFor(i)
		}
	}
	if fallback < 0 {
		return ""
	}
	return x.tokenFor(fallback)
}

// tokenFor maps an entry dropped as a duplicate image onto the kept one.
func (x *EmoteIndex) tokenFor(i int) string {
	for _, j := range x.byCode[x.entries[i].code] {
		if x.entries[j].emoji.URL == x.entries[i].emoji.URL {
			return x.tokenOf(j)
		}
	}
	return x.tokenOf(i)
}

func samePack(e emoteEntry, pack state.CustomEmojiPack) bool {
	if pack.ID != "" {
		return e.packID == pack.ID
	}
	if pack.RoomID != "" {
		return e.roomID == string(pack.RoomID) && e.stateKey == pack.StateKey
	}
	// A recent item from the personal pack has no room.
	return e.roomID == "" && e.packID == "user"
}

// emoteTokenSpans returns the byte ranges of the :token: spans in text that
// claims accepts, outside Markdown code spans and fences, scanning as
// BuildTextContentFull does.
func emoteTokenSpans(text string, claims func(string) bool) [][2]int {
	var spans [][2]int
	n := len(text)
	inCodeTicks := 0
	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			if count := j - i; inCodeTicks == 0 {
				inCodeTicks = count
			} else if count == inCodeTicks {
				inCodeTicks = 0
			}
			i = j
			continue
		}
		if inCodeTicks == 0 && text[i] == ':' {
			if j := emoteTokenEnd(text, i); j > 0 && claims(text[i+1:j]) {
				spans = append(spans, [2]int{i, j + 1})
				i = j + 1
				continue
			}
		}
		i++
	}
	return spans
}

// emoteTokenEnd returns the index of the colon closing a token that opens at
// i, or -1.
func emoteTokenEnd(text string, i int) int {
	n := len(text)
	j := i + 1
	for j < n && text[j] != ':' && text[j] != '`' && text[j] != ' ' && text[j] != '\t' && text[j] != '\n' && text[j] != '\r' {
		j++
	}
	if j < n && text[j] == ':' && j > i+1 {
		return j
	}
	return -1
}

// AmbiguousTokens lists, in order of first appearance, the tokens in text
// that more than one image answers to.
func (x *EmoteIndex) AmbiguousTokens(text string) []EmoteChoice {
	if x == nil || !strings.Contains(text, ":") {
		return nil
	}
	var out []EmoteChoice
	seen := make(map[string]bool)
	for _, span := range emoteTokenSpans(text, x.Claims) {
		token := text[span[0]+1 : span[1]-1]
		if seen[token] {
			continue
		}
		seen[token] = true
		if cands := x.Candidates(token); len(cands) > 1 {
			out = append(out, EmoteChoice{Token: token, Candidates: cands})
		}
	}
	return out
}

// AmbiguousTokensInDoc lists, in order of first appearance, bare :token:
// shortcodes in doc's plain text nodes (outside code blocks, code marks, links,
// and already-resolved customEmote atoms) that more than one image answers to.
func (x *EmoteIndex) AmbiguousTokensInDoc(doc *richeditor.Node) []EmoteChoice {
	if x == nil || doc == nil {
		return nil
	}
	var out []EmoteChoice
	seen := make(map[string]bool)
	var walk func(n *richeditor.Node)
	walk = func(n *richeditor.Node) {
		if n == nil {
			return
		}
		if n.Type != nil && n.Type.Spec.Code {
			return
		}
		if n.IsText() {
			for _, m := range n.Marks {
				if m.Type != nil && (m.Type.Name == "code" || m.Type.Name == "link") {
					return
				}
			}
			s := n.Text
			if !strings.Contains(s, ":") {
				return
			}
			for i := 0; i < len(s); {
				if s[i] == ':' {
					if j := emoteTokenEnd(s, i); j > 0 {
						token := s[i+1 : j]
						if x.Claims(token) && !seen[token] {
							seen[token] = true
							if cands := x.Candidates(token); len(cands) > 1 {
								out = append(out, EmoteChoice{Token: token, Candidates: cands})
							}
						}
						i = j + 1
						continue
					}
				}
				i++
			}
			return
		}
		for i := range n.ChildCount() {
			walk(n.Child(i))
		}
	}
	walk(doc)
	return out
}

// AmbiguousTokensInDraft lists ambiguous :token: shortcodes in draft (walking
// only plain text nodes outside code/links/customEmote atoms for rich ASTs, or
// scanning Markdown outside backtick spans for raw Markdown drafts).
func (x *EmoteIndex) AmbiguousTokensInDraft(draft mxrich.Draft) []EmoteChoice {
	if draft.IsRich() {
		return x.AmbiguousTokensInDoc(draft.Doc)
	}
	return x.AmbiguousTokens(draft.Markdown)
}

// ReplaceEmoteCandidateInDraft replaces every bare :token: in draft with cand:
// in Rich Text ASTs it inserts a resolved customEmote atom (or Unicode text)
// directly without Markdown round-tripping; in Markdown drafts it rewrites the
// raw text.
func (x *EmoteIndex) ReplaceEmoteCandidateInDraft(draft mxrich.Draft, token string, cand EmoteCandidate) mxrich.Draft {
	if draft.IsRich() {
		var emote *mxrich.EmoteInfo
		if cand.Unicode == "" {
			short := cand.Token
			if short == "" {
				short = cand.Emoji.Shortcode
			}
			emote = &mxrich.EmoteInfo{
				Src:       cand.Emoji.URL,
				Shortcode: short,
				Alt:       cand.Emoji.Body,
			}
		}
		updated, _ := mxrich.ReplaceEmoteInDoc(draft.Doc, token, emote, cand.Unicode)
		return mxrich.RichDraft(updated)
	}
	return mxrich.MarkdownDraft(x.ReplaceEmoteCandidate(draft.Markdown, token, cand))
}

// ReplaceEmoteToken swaps every :token: in text, outside code, for
// :replacement:.
func (x *EmoteIndex) ReplaceEmoteToken(text, token, replacement string) string {
	if replacement == "" {
		return text
	}
	return x.replaceEmoteTokenRaw(text, token, ":"+replacement+":")
}

// ReplaceEmoteCandidate swaps every :token: in text, outside code, for cand:
// its Unicode glyph when cand is a standard emoji, or :cand.Token: otherwise.
func (x *EmoteIndex) ReplaceEmoteCandidate(text, token string, cand EmoteCandidate) string {
	if cand.Unicode != "" {
		return x.replaceEmoteTokenRaw(text, token, cand.Unicode)
	}
	return x.ReplaceEmoteToken(text, token, cand.Token)
}

func (x *EmoteIndex) replaceEmoteTokenRaw(text, token, replacement string) string {
	if x == nil || token == "" || replacement == "" {
		return text
	}
	var b strings.Builder
	last := 0
	for _, span := range emoteTokenSpans(text, x.Claims) {
		if text[span[0]+1:span[1]-1] != token {
			continue
		}
		b.WriteString(text[last:span[0]])
		b.WriteString(replacement)
		last = span[1]
	}
	if last == 0 {
		return text
	}
	b.WriteString(text[last:])
	return b.String()
}
