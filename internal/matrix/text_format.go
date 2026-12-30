// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/richeditor"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

var messageRichSchema = sync.OnceValue(func() *richeditor.Schema {
	s, err := mxrich.NewSchema(mxrich.ProfileMessage)
	if err != nil {
		panic(err)
	}
	return s
})

func matrixEncodeOptions(formatted bool, packs []state.CustomEmojiPack, members []state.Member) mxrich.EncodeOptions {
	if !formatted {
		return mxrich.EncodeOptions{PlainOnly: true}
	}
	emotes := NewEmoteIndex(packs)
	var memberNames map[id.UserID]string
	if len(members) > 0 {
		memberNames = make(map[id.UserID]string, len(members))
		for _, m := range members {
			if m.UserID != "" {
				// Other clients label the pill themselves, so it carries the
				// name without the user ID that disambiguation adds.
				memberNames[m.UserID] = state.NameBesideUserID(m.DisplayName, m.UserID)
			}
		}
	}
	return mxrich.EncodeOptions{
		ResolveUserDisplayName: func(uid id.UserID) string {
			return memberNames[uid]
		},
		ResolveEmote: func(sc string) (mxrich.EmoteInfo, bool) {
			em, ok := emotes.Resolve(sc)
			if !ok {
				return mxrich.EmoteInfo{}, false
			}
			short := typeableShortcode(em.Shortcode)
			if short == "" {
				short = sc
			}
			alt := strings.TrimSpace(em.Body)
			if alt == "" {
				alt = short
			}
			return mxrich.EmoteInfo{
				Src:       em.URL,
				Shortcode: short,
				Alt:       alt,
			}, true
		},
		ClaimedEmote: emotes.Claims,
		ExpandUnicodeEmoji: func(sc string) (string, bool) {
			if em, ok := base.EmojiByShortcode(sc); ok {
				return em.Emoji, true
			}
			return "", false
		},
	}
}

// BuildRichTextContent encodes a Rich Text editor AST directly into a Matrix
// m.text message payload without a Markdown round-trip. When formatted is
// false, PlainOnly emits literal text with no HTML or mentions.
func BuildRichTextContent(doc *richeditor.Node, formatted bool, packs []state.CustomEmojiPack, members []state.Member) *event.MessageEventContent {
	return mxrich.EncodeMatrix(doc, matrixEncodeOptions(formatted, packs, members))
}

// BuildTextContentFull constructs a Matrix m.text message payload, parsing
// Markdown into a rich document and encoding it via mxrich.EncodeMatrix
// (expanding MSC2545 :shortcode: custom emojis, standard Unicode emoji
// shortcodes, and @user:server / #room:server mentions unless formatted is
// false).
func BuildTextContentFull(text string, formatted bool, packs []state.CustomEmojiPack, members []state.Member) *event.MessageEventContent {
	if !formatted {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    text,
		}
	}
	encOpts := matrixEncodeOptions(true, packs, members)
	doc, err := mxrich.DecodeMarkdownWithOptions(messageRichSchema(), text, mxrich.DecodeOptions{
		ResolveUserDisplayName: encOpts.ResolveUserDisplayName,
		ResolveEmote:           encOpts.ResolveEmote,
	})
	if err != nil || doc == nil {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    text,
		}
	}
	return mxrich.EncodeMatrix(doc, encOpts)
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

func isDefaultShortcodeBeforeNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == ':' || b == '/'
}

func isDefaultShortcodeAfterNeighbor(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '/'
}

// ExpandDefaultEmojiShortcodes translates standard Unicode :shortcode: tokens
// outside Markdown code spans while leaving shortcodes claimed by packs intact.
func ExpandDefaultEmojiShortcodes(text string, packs []state.CustomEmojiPack) string {
	if !strings.Contains(text, ":") {
		return text
	}
	emotes := NewEmoteIndex(packs)
	var bodyBuf strings.Builder
	bodyBuf.Grow(len(text))
	n := len(text)
	inCodeTicks := 0
	prevWasEmoji := false
	changed := false

	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			count := j - i
			bodyBuf.WriteString(text[i:j])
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
			if j := emoteTokenEnd(text, i); j > 0 {
				sc := text[i+1 : j]
				if em, ok := emotes.Resolve(sc); ok {
					if plain := typeableShortcode(em.Shortcode); plain != sc {
						bodyBuf.WriteString(":" + plain + ":")
						changed = true
					} else {
						bodyBuf.WriteString(text[i : j+1])
					}
					prevWasEmoji = true
					i = j + 1
					continue
				}
				if emotes.Claims(sc) {
					bodyBuf.WriteString(text[i : j+1])
					prevWasEmoji = false
					i = j + 1
					continue
				}
				prevOK := i == 0 || prevWasEmoji || !isDefaultShortcodeBeforeNeighbor(text[i-1])
				nextOK := j+1 == n || !isDefaultShortcodeAfterNeighbor(text[j+1])
				if prevOK && nextOK {
					if em, ok := base.EmojiByShortcode(sc); ok {
						bodyBuf.WriteString(em.Emoji)
						changed = true
						prevWasEmoji = true
						i = j + 1
						continue
					}
				}
			}
		}
		bodyBuf.WriteByte(text[i])
		prevWasEmoji = false
		i++
	}
	if !changed {
		return text
	}
	return bodyBuf.String()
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
