// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"html"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

// BuildTextContentFull constructs a Matrix m.text message payload, rendering
// Markdown, expanding MSC2545 :shortcode: custom emojis and standard Unicode
// emoji shortcodes, and converting @user:server mentions into matrix.to HTML
// pills + m.mentions.user_ids.
func BuildTextContentFull(text string, formatted bool, packs []state.CustomEmojiPack, members []state.Member) *event.MessageEventContent {
	if !formatted {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    text,
		}
	}
	emotes := CustomEmojiMap(packs)
	bodyOut := text
	mdInput := text
	var replacements []emotePlaceholder
	if strings.Contains(mdInput, ":") {
		var emoteReps []emotePlaceholder
		bodyOut, mdInput, emoteReps = expandInlineEmojisForMarkdown(mdInput, emotes)
		replacements = append(replacements, emoteReps...)
	}
	var mentioned []id.UserID
	var roomMention bool
	if strings.Contains(mdInput, "@") {
		var mentionReps []emotePlaceholder
		mdInput, mentionReps, mentioned, roomMention = protectUserMentionsForMarkdown(mdInput, members)
		replacements = append(replacements, mentionReps...)
	}
	if strings.Contains(mdInput, "#") && strings.Contains(mdInput, ":") {
		var roomReps []emotePlaceholder
		mdInput, roomReps = protectRoomMentionsForMarkdown(mdInput)
		replacements = append(replacements, roomReps...)
	}
	rendered := format.RenderMarkdown(mdInput, true, false)
	if rendered.MsgType == "" {
		rendered.MsgType = event.MsgText
	}
	rendered.Body = bodyOut
	if len(replacements) > 0 {
		if rendered.Format == event.FormatHTML && rendered.FormattedBody != "" {
			rendered.FormattedBody = restoreCustomEmotePlaceholders(rendered.FormattedBody, replacements)
		} else {
			escaped := strings.ReplaceAll(html.EscapeString(mdInput), "\n", "<br/>")
			rendered.Format = event.FormatHTML
			rendered.FormattedBody = restoreCustomEmotePlaceholders(escaped, replacements)
		}
	}
	if len(mentioned) > 0 || roomMention {
		if rendered.Mentions == nil {
			rendered.Mentions = &event.Mentions{}
		}
		rendered.Mentions.UserIDs = append(rendered.Mentions.UserIDs, mentioned...)
		rendered.Mentions.Room = roomMention
	}
	return &rendered
}

type rawImagePack struct {
	Pack struct {
		DisplayName string              `json:"display_name"`
		AvatarURL   id.ContentURIString `json:"avatar_url"`
		Usage       []string            `json:"usage"`
	} `json:"pack"`
	Images map[string]rawPackImage `json:"images"`
}

type rawPackImage struct {
	URL   id.ContentURIString `json:"url"`
	Body  string              `json:"body"`
	Usage []string            `json:"usage"`
	Info  jsontext.Value      `json:"info"`
	Order *int                `json:"-"`
}

func (img *rawPackImage) UnmarshalJSON(data []byte) error {
	type plain rawPackImage
	if err := json.Unmarshal(data, (*plain)(img)); err != nil {
		return err
	}
	var top map[string]jsontext.Value
	if err := json.Unmarshal(data, &top); err != nil {
		return err
	}
	if order, ok := top[msc.ImageOrder.Unstable]; ok {
		return json.Unmarshal(order, &img.Order)
	}
	return nil
}

type rawImagePackRooms struct {
	Rooms map[id.RoomID]map[string]jsontext.Value `json:"rooms"`
}

// ParseImagePackForUsage parses an MSC2545 image pack JSON payload filtered to
// entries matching usage ("emoticon" or "sticker").
func ParseImagePackForUsage(raw jsontext.Value, packID, fallbackName, usage string) *state.CustomEmojiPack {
	return parseImagePackForUsage(raw, packID, fallbackName, "", usage)
}

func parseImagePackForUsage(raw jsontext.Value, packID, fallbackName string, fallbackAvatar id.ContentURIString, usage string) *state.CustomEmojiPack {
	return parseImagePackContent(raw, usage).pack(packID, fallbackName, fallbackAvatar, usage)
}

// imagePackContent is what a pack's JSON says for one usage: its images and
// its own name and avatar, before the fallbacks its source supplies.
type imagePackContent struct {
	name   string
	avatar id.ContentURIString // empty unless the pack sets a valid one
	emojis []state.CustomEmoji
}

func parseImagePackContent(raw jsontext.Value, usage string) *imagePackContent {
	if len(raw) == 0 {
		return nil
	}
	var parsed rawImagePack
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	if len(parsed.Images) == 0 {
		return nil
	}

	defaultMatches := usage == "" || len(parsed.Pack.Usage) == 0 || slices.Contains(parsed.Pack.Usage, usage)
	emojis := make([]state.CustomEmoji, 0, len(parsed.Images))

	// Start in shortcode order so ties sort deterministically.
	shortcodes := make([]string, 0, len(parsed.Images))
	for sc := range parsed.Images {
		shortcodes = append(shortcodes, sc)
	}
	slices.Sort(shortcodes)

	for _, sc := range shortcodes {
		img := parsed.Images[sc]
		if !validPackMXC(img.URL) {
			continue
		}
		matches := defaultMatches
		if usage != "" && len(img.Usage) > 0 {
			matches = slices.Contains(img.Usage, usage)
		}
		if !matches {
			continue
		}
		body := img.Body
		if body == "" {
			body = sc
		}
		var info struct {
			MIME   string `json:"mimetype"`
			Width  int    `json:"w"`
			Height int    `json:"h"`
			Size   int64  `json:"size"`
		}
		_ = json.Unmarshal(img.Info, &info)
		ce := state.CustomEmoji{
			Shortcode: sc,
			Body:      body,
			URL:       img.URL,
			MIME:      info.MIME,
			Width:     info.Width,
			Height:    info.Height,
			Size:      info.Size,
			ImageInfo: string(img.Info),
		}
		if img.Order != nil {
			ce.Order = *img.Order
			ce.HasOrder = true
		}
		emojis = append(emojis, ce)
	}
	if len(emojis) == 0 {
		return nil
	}

	slices.SortStableFunc(emojis, func(a, b state.CustomEmoji) int {
		if a.HasOrder != b.HasOrder {
			if a.HasOrder {
				return -1
			}
			return 1
		}
		if a.HasOrder && a.Order != b.Order {
			return cmp.Compare(a.Order, b.Order)
		}
		return strings.Compare(strings.ToLower(a.Shortcode), strings.ToLower(b.Shortcode))
	})

	content := &imagePackContent{name: strings.TrimSpace(parsed.Pack.DisplayName), emojis: emojis}
	if validPackMXC(parsed.Pack.AvatarURL) {
		content.avatar = parsed.Pack.AvatarURL
	}
	return content
}

// pack names and pictures c as packID, falling back to its source's name
// and avatar, then to its first image. The pack shares c's images.
func (c *imagePackContent) pack(packID, fallbackName string, fallbackAvatar id.ContentURIString, usage string) *state.CustomEmojiPack {
	if c == nil {
		return nil
	}
	name := c.name
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}
	if name == "" {
		if usage == "sticker" {
			name = "Stickers"
		} else {
			name = "Custom Emojis"
		}
	}
	avatar := c.avatar
	if avatar == "" && validPackMXC(fallbackAvatar) {
		avatar = fallbackAvatar
	}
	if avatar == "" {
		avatar = c.emojis[0].URL
	}
	return &state.CustomEmojiPack{
		ID:        packID,
		Name:      name,
		AvatarMXC: avatar,
		Emojis:    c.emojis,
	}
}

func validPackMXC(uri id.ContentURIString) bool {
	parsed, err := uri.Parse()
	return err == nil && id.ValidateServerName(parsed.Homeserver) && id.IsValidMediaID(parsed.FileID)
}

// ParseImagePackRooms extracts watched room/state_key pairs from a Matrix
// m.image_pack.rooms or im.ponies.emote_rooms account data payload.
func ParseImagePackRooms(raw jsontext.Value) map[id.RoomID][]string {
	if len(raw) == 0 {
		return nil
	}
	var parsed rawImagePackRooms
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Rooms) == 0 {
		return nil
	}
	out := make(map[id.RoomID][]string, len(parsed.Rooms))
	for rid, packs := range parsed.Rooms {
		if rid == "" || len(packs) == 0 {
			continue
		}
		keys := make([]string, 0, len(packs))
		for stateKey := range packs {
			keys = append(keys, stateKey)
		}
		slices.Sort(keys)
		out[rid] = keys
	}
	return out
}

// CustomEmojiMap builds a shortcode -> CustomEmoji lookup table from packs,
// giving earlier packs priority on shortcode collisions.
func CustomEmojiMap(packs []state.CustomEmojiPack) map[string]state.CustomEmoji {
	if len(packs) == 0 {
		return nil
	}
	out := make(map[string]state.CustomEmoji)
	for _, pack := range packs {
		for _, em := range pack.Emojis {
			if em.Shortcode == "" || !validPackMXC(em.URL) {
				continue
			}
			if q := QualifiedEmojiShortcode(pack, em.Shortcode); q != "" {
				if _, exists := out[q]; !exists {
					out[q] = em
				}
			}
			if _, exists := out[em.Shortcode]; !exists {
				out[em.Shortcode] = em
			}
		}
	}
	return out
}

type emotePlaceholder struct {
	token   string
	imgHTML string
}

func formatCustomEmoteImgTag(sc string, em state.CustomEmoji) string {
	if em.Shortcode != "" {
		sc = em.Shortcode
	}
	description := em.Body
	if description == "" {
		description = sc
	}
	var b strings.Builder
	b.WriteString(`<img data-mx-emoticon height="32" src="`)
	b.WriteString(html.EscapeString(string(em.URL)))
	b.WriteString(`" alt="`)
	b.WriteString(html.EscapeString(description))
	b.WriteString(`" title="`)
	b.WriteString(html.EscapeString(sc))
	b.WriteString(`"/>`)
	return b.String()
}

func isDefaultShortcodeBeforeNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == ':' || b == '/'
}

func isDefaultShortcodeAfterNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '/'
}

// ExpandDefaultEmojiShortcodes translates standard Unicode :shortcode: tokens
// outside Markdown code spans while leaving shortcodes claimed by packs intact.
func ExpandDefaultEmojiShortcodes(text string, packs []state.CustomEmojiPack) string {
	bodyOut, _, _ := expandInlineEmojisForMarkdown(text, CustomEmojiMap(packs))
	return bodyOut
}

// expandInlineEmojisForMarkdown expands :shortcode: tokens outside Markdown
// backtick code spans/fences. Custom MSC2545 emotes take precedence and become
// alphanumeric placeholders in mdOut (while keeping :shortcode: in bodyOut) so
// underscores inside shortcodes are never mangled into <em> tags; unmatched
// standard Unicode shortcodes translate to their Unicode glyph in both outputs.
func expandInlineEmojisForMarkdown(text string, emotes map[string]state.CustomEmoji) (bodyOut, mdOut string, reps []emotePlaceholder) {
	if !strings.Contains(text, ":") {
		return text, text, nil
	}
	var bodyBuf, mdBuf strings.Builder
	bodyBuf.Grow(len(text))
	mdBuf.Grow(len(text) + 32)
	n := len(text)
	inCodeTicks := 0
	prevWasEmoji := false
	changedBody := false

	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			count := j - i
			bodyBuf.WriteString(text[i:j])
			mdBuf.WriteString(text[i:j])
			if inCodeTicks == 0 {
				inCodeTicks = count
			} else if count == inCodeTicks {
				inCodeTicks = 0
			}
			prevWasEmoji = false
			i = j
			continue
		}
		if inCodeTicks == 0 && text[i] == ':' {
			j := i + 1
			for j < n && text[j] != ':' && text[j] != '`' && text[j] != ' ' && text[j] != '\t' && text[j] != '\n' && text[j] != '\r' {
				j++
			}
			if j < n && text[j] == ':' && j > i+1 {
				sc := text[i+1 : j]
				if em, ok := emotes[sc]; ok {
					tok := fmt.Sprintf("CRYCHICEMOTE%dX", len(reps))
					for strings.Contains(text, tok) {
						tok += "Z"
					}
					reps = append(reps, emotePlaceholder{token: tok, imgHTML: formatCustomEmoteImgTag(sc, em)})
					bodyBuf.WriteString(text[i : j+1])
					mdBuf.WriteString(tok)
					prevWasEmoji = true
					i = j + 1
					continue
				}
				prevOK := i == 0 || prevWasEmoji || !isDefaultShortcodeBeforeNeighbor(text[i-1])
				nextOK := j+1 == n || !isDefaultShortcodeAfterNeighbor(text[j+1])
				if prevOK && nextOK {
					if em, ok := base.EmojiByShortcode(sc); ok {
						bodyBuf.WriteString(em.Emoji)
						mdBuf.WriteString(em.Emoji)
						changedBody = true
						prevWasEmoji = true
						i = j + 1
						continue
					}
				}
			}
		}
		bodyBuf.WriteByte(text[i])
		mdBuf.WriteByte(text[i])
		prevWasEmoji = false
		i++
	}
	if !changedBody && len(reps) == 0 {
		return text, text, nil
	}
	if !changedBody {
		return text, mdBuf.String(), reps
	}
	return bodyBuf.String(), mdBuf.String(), reps
}

func restoreCustomEmotePlaceholders(htmlStr string, reps []emotePlaceholder) string {
	out := htmlStr
	for _, r := range reps {
		out = strings.ReplaceAll(out, r.token, r.imgHTML)
	}
	return out
}

// ImageSourcePackRef is an MSC4459 image pack reference linking an mxc:// URI
// back to its source room state pack.
type ImageSourcePackRef struct {
	RoomID    id.RoomID `json:"room_id"`
	Via       []string  `json:"via,omitempty"`
	StateKey  string    `json:"state_key"`
	Shortcode string    `json:"shortcode,omitempty"`
}

// ParseImageSourcePack extracts an MSC4459 source pack reference for mxc from
// an event's JSON content (checking both stable m.image_source_packs and
// unstable com.beeper.msc4459.image_source_packs).
func ParseImageSourcePack(raw jsontext.Value, mxc string) *ImageSourcePackRef {
	if len(raw) == 0 || mxc == "" {
		return nil
	}
	var top map[string]jsontext.Value
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	names := msc.ImageSourcePacks.Reads()
	packs := make([]map[string]ImageSourcePackRef, len(names))
	for i, name := range names {
		if v, ok := top[name]; ok && json.Unmarshal(v, &packs[i]) != nil {
			return nil
		}
	}
	for _, pack := range packs {
		if ref, ok := pack[mxc]; ok && ref.RoomID != "" {
			return &ref
		}
	}
	return nil
}

// SanitizeEmojiShortcode normalizes a user-provided custom emoji shortcode.
func SanitizeEmojiShortcode(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, ":")
	s = strings.ReplaceAll(s, " ", "_")
	return s
}

func sanitizePackShortcodePrefix(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	prevUnderscore := true
	for _, r := range strings.TrimSpace(raw) {
		switch r {
		case ' ', '\t', '\r', '\n', ':', '`', '<', '>', '_':
			if !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		default:
			b.WriteRune(r)
			prevUnderscore = false
		}
	}
	return strings.Trim(b.String(), "_")
}

// QualifiedEmojiShortcode adds a readable pack prefix for search and legacy drafts.
func QualifiedEmojiShortcode(pack state.CustomEmojiPack, shortcode string) string {
	sc := SanitizeEmojiShortcode(shortcode)
	if sc == "" {
		return ""
	}
	prefix := sanitizePackShortcodePrefix(pack.Name)
	if prefix == "" {
		return sc
	}
	if strings.HasPrefix(strings.ToLower(sc), strings.ToLower(prefix)+"_") {
		return sc
	}
	return prefix + "_" + sc
}
