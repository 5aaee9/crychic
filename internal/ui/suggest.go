// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"

	"crychic/internal/theme"
)

// composerSuggestItem represents a single entry in the reusable composer
// autocomplete popup (used for slash commands, mentions, rooms, and emojis).
type composerSuggestItem struct {
	ID          string
	Label       string
	Usage       string
	Description string
	Insert      string
	Icon        func() *core.SVG
	// Optional avatar fields for user/room/space rows.
	AvatarAbbr  string
	AvatarMXC   id.ContentURIString
	AvatarColor int
	HasAvatar   bool
	IsSpace     bool
	// Optional emoji or custom inline emote preview fields.
	EmojiGlyph string
	EmoteMXC   id.ContentURIString
	EmoteMIME  string
}

// slashSuggestItems lists the built-in slash commands and the commands of
// the room's bots that match query. Built-in commands come first, as they
// take precedence when both share a name.
func (a *App) slashSuggestItems(cx *core.Scope, roomID id.RoomID, query string) []composerSuggestItem {
	q := strings.ToLower(strings.TrimSpace(query))
	prefix, other := builtinSlashSuggestItems(cx, q)
	botPrefix, botOther := a.botCommandSuggestItems(roomID, q)
	return slices.Concat(prefix, botPrefix, other, botOther)
}

func builtinSlashSuggestItems(cx *core.Scope, q string) (prefix, other []composerSuggestItem) {
	msgs := locales.For(cx)
	for _, cmd := range matrix.SlashCommands {
		usage, desc := formatSlashCommandMeta(msgs, cmd.Name)
		ins := "/" + cmd.Name
		if cmd.TakesArgs {
			ins += " "
		}
		item := composerSuggestItem{
			ID:          "cmd:" + cmd.Name,
			Label:       "/" + cmd.Name,
			Usage:       usage,
			Description: desc,
			Insert:      ins,
			Icon:        lucide.Terminal,
		}
		if q == "" {
			prefix = append(prefix, item)
			continue
		}
		name := strings.ToLower(cmd.Name)
		if strings.HasPrefix(name, q) {
			prefix = append(prefix, item)
		} else if strings.Contains(name, q) || strings.Contains(strings.ToLower(desc), q) {
			other = append(other, item)
		}
	}
	for _, cmd := range matrix.GomuksCommands() {
		desc := formatGomuksCommandDesc(msgs, cmd)
		item := composerSuggestItem{
			ID:          "cmd:" + cmd.Command,
			Label:       "/" + cmd.Command,
			Usage:       botCommandUsage(cmd),
			Description: desc,
			Insert:      botCommandInsert(cmd, false),
			Icon:        lucide.Terminal,
		}
		if q == "" {
			prefix = append(prefix, item)
			continue
		}
		name := strings.ToLower(cmd.Command)
		switch {
		case strings.HasPrefix(name, q):
			prefix = append(prefix, item)
		case strings.Contains(name, q) || strings.Contains(strings.ToLower(desc), q) ||
			slices.ContainsFunc(cmd.Aliases, func(alias string) bool { return strings.Contains(strings.ToLower(alias), q) }):
			other = append(other, item)
		}
	}
	return prefix, other
}

func (a *App) mentionSuggestItems(cx *core.Scope, roomID id.RoomID, query string) []composerSuggestItem {
	if roomID == "" {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var out []composerSuggestItem
	if strings.HasPrefix("room", q) && a.roomModerationCaps(roomID).CanNotifyRoom {
		out = append(out, composerSuggestItem{
			ID:          "room-mention",
			Label:       "@room",
			Description: locales.MentionRoomDescription(cx),
			Insert:      "@room ",
			Icon:        lucide.Users,
		})
	}
	var prefix, other []state.Member
	match := func(m state.Member) {
		if q == "" {
			prefix = append(prefix, m)
			return
		}
		name := strings.ToLower(m.DisplayName)
		uid := strings.ToLower(string(m.UserID))
		local := strings.TrimPrefix(uid, "@")
		if strings.HasPrefix(name, q) || strings.HasPrefix(local, q) || strings.HasPrefix(uid, q) {
			prefix = append(prefix, m)
		} else if strings.Contains(name, q) || strings.Contains(uid, q) {
			other = append(other, m)
		}
	}
	withMembersStore(a, func(st *state.Store) {
		if ms := st.Members[roomID]; len(ms) > 0 {
			for _, m := range ms {
				match(m)
			}
			return
		}
		// Fall back to recent senders until the member list loads.
		a.observeActiveTimeline()
		seen := make(map[id.UserID]struct{})
		tl := st.Timelines[roomID]
		for i := len(tl) - 1; i >= 0; i-- {
			m := tl[i]
			if m == nil || m.Sender == "" {
				continue
			}
			if _, dup := seen[m.Sender]; dup {
				continue
			}
			seen[m.Sender] = struct{}{}
			name := m.SenderName
			if name == "" {
				name = string(m.Sender)
			}
			match(state.Member{
				UserID:      m.Sender,
				DisplayName: name,
				Abbr:        state.AbbrFor(name),
				AvatarMXC:   m.SenderAvatarMXC,
				ColorIndex:  m.SenderColorIdx,
			})
		}
	})
	byName := func(a, b state.Member) int {
		if c := strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName)); c != 0 {
			return c
		}
		return cmp.Compare(a.UserID, b.UserID)
	}
	const maxMentionResults = 25
	slices.SortFunc(prefix, byName)
	matched := prefix[:min(len(prefix), maxMentionResults)]
	if remaining := maxMentionResults - len(matched); remaining > 0 {
		slices.SortFunc(other, byName)
		matched = append(matched, other[:min(len(other), remaining)]...)
	}
	for _, m := range matched {
		// The user ID shows beneath the name.
		name := state.NameBesideUserID(m.DisplayName, m.UserID)
		if name == "" {
			name = string(m.UserID)
		}
		abbr := m.Abbr
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		out = append(out, composerSuggestItem{
			ID:          "user:" + string(m.UserID),
			Label:       name,
			Description: string(m.UserID),
			Insert:      string(m.UserID) + " ",
			AvatarAbbr:  abbr,
			AvatarMXC:   m.AvatarMXC,
			AvatarColor: m.ColorIndex,
			HasAvatar:   true,
		})
	}
	return out
}

func (a *App) roomSuggestItems(cx *core.Scope, query string) []composerSuggestItem {
	type roomMatch struct {
		ID             id.RoomID
		CanonicalAlias id.RoomAlias
		Name, Abbr     string
		AvatarMXC      id.ContentURIString
		ColorIndex     int
		IsSpace        bool
		prefix         bool
		lowerName      string
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var matched []roomMatch
	withRoomListStore(a, func(st *state.Store) {
		for _, r := range st.Rooms {
			if r == nil || r.DMUserID != "" || st.HiddenByUpgradeLocked(r) {
				continue
			}
			name := strings.ToLower(r.Name)
			alias := strings.ToLower(string(r.CanonicalAlias))
			prefix := strings.HasPrefix(name, q) || strings.HasPrefix(alias, q) || strings.HasPrefix(strings.TrimPrefix(alias, "#"), q)
			if !prefix && !strings.Contains(name, q) && !strings.Contains(alias, q) &&
				!strings.Contains(strings.ToLower(string(r.ID)), q) {
				continue
			}
			matched = append(matched, roomMatch{
				ID: r.ID, CanonicalAlias: r.CanonicalAlias, Name: r.Name, Abbr: r.Abbr,
				AvatarMXC: r.AvatarMXC, ColorIndex: r.ColorIndex, IsSpace: r.IsSpace,
				prefix: prefix, lowerName: name,
			})
		}
	})
	if len(matched) == 0 {
		return nil
	}
	slices.SortFunc(matched, func(a, b roomMatch) int {
		if a.prefix != b.prefix {
			if a.prefix {
				return -1
			}
			return 1
		}
		if a.IsSpace != b.IsSpace {
			if a.IsSpace {
				return 1 // rooms first, then spaces
			}
			return -1
		}
		if c := strings.Compare(a.lowerName, b.lowerName); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	const maxRoomResults = 25
	if len(matched) > maxRoomResults {
		matched = matched[:maxRoomResults]
	}
	out := make([]composerSuggestItem, 0, len(matched))
	for _, r := range matched {
		name := r.Name
		if name == "" {
			if r.CanonicalAlias != "" {
				name = string(r.CanonicalAlias)
			} else {
				name = string(r.ID)
			}
		}
		abbr := r.Abbr
		if abbr == "" {
			abbr = state.AbbrFor(name)
		}
		desc := string(r.CanonicalAlias)
		insert := string(r.CanonicalAlias)
		if insert == "" {
			desc = string(r.ID)
			insert = r.ID.URI().MatrixToURL()
		}
		if r.IsSpace {
			desc = locales.SuggestSpaceDesc(cx, desc)
		}
		out = append(out, composerSuggestItem{
			ID:          "room:" + string(r.ID),
			Label:       name,
			Description: desc,
			Insert:      insert + " ",
			AvatarAbbr:  abbr,
			AvatarMXC:   r.AvatarMXC,
			AvatarColor: r.ColorIndex,
			HasAvatar:   true,
			IsSpace:     r.IsSpace,
		})
	}
	return out
}

func (a *App) emojiSuggestItems(cx *core.Scope, roomID id.RoomID, query string) []composerSuggestItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if len(q) < 2 || strings.Contains(q, ":") {
		return nil
	}

	const maxEmojiSuggestResults = 25
	var customExact, customPrefix, customOther []composerSuggestItem
	if packs := a.customEmojiPacks(roomID); len(packs) > 0 {
		index := matrix.NewEmoteIndex(packs)
		seenTokens := make(map[string]struct{})
		for _, pack := range packs {
			packLower := strings.ToLower(pack.Name)
			for _, em := range pack.Emojis {
				if em.Shortcode == "" || em.URL == "" {
					continue
				}
				token := index.TokenFor(pack, em)
				if token == "" {
					continue
				}
				if _, dup := seenTokens[token]; dup {
					continue
				}
				seenTokens[token] = struct{}{}
				sc := strings.ToLower(em.Shortcode)
				tok := strings.ToLower(token)
				body := strings.ToLower(em.Body)
				item := composerSuggestItem{
					ID:          "emote:" + token,
					Label:       ":" + token + ":",
					Description: pack.Name,
					Insert:      ":" + token + ": ",
					EmoteMXC:    em.URL,
					EmoteMIME:   em.MIME,
				}
				switch {
				case sc == q || tok == q:
					customExact = append(customExact, item)
				case strings.HasPrefix(sc, q) || strings.HasPrefix(tok, q):
					customPrefix = append(customPrefix, item)
				case strings.Contains(sc, q) || strings.Contains(tok, q) || strings.Contains(body, q) || (packLower != "" && strings.Contains(packLower, q)):
					customOther = append(customOther, item)
				}
			}
		}
	}

	lang := cx.Env().Locale()
	emojiLabel := locales.PickerTabEmoji(cx)
	seenUnicode := make(map[string]struct{})
	var unicodeExact, unicodeSearch []composerSuggestItem
	if em, ok := base.EmojiByShortcode(q, lang); ok && em.Emoji != "" {
		seenUnicode[em.Emoji] = struct{}{}
		desc := em.Name
		if desc == "" {
			desc = emojiLabel
		}
		unicodeExact = append(unicodeExact, composerSuggestItem{
			ID:          "emoji:" + em.Emoji,
			Label:       ":" + q + ":",
			Description: desc,
			Insert:      em.Emoji + " ",
			EmojiGlyph:  em.Emoji,
		})
	}
	for _, em := range base.SearchEmojis(q, lang) {
		if em.Emoji == "" {
			continue
		}
		if _, dup := seenUnicode[em.Emoji]; dup {
			continue
		}
		seenUnicode[em.Emoji] = struct{}{}
		label := em.Name
		if label == "" {
			label = em.Emoji
		}
		unicodeSearch = append(unicodeSearch, composerSuggestItem{
			ID:          "emoji:" + em.Emoji,
			Label:       label,
			Description: emojiLabel,
			Insert:      em.Emoji + " ",
			EmojiGlyph:  em.Emoji,
		})
		if len(unicodeSearch) >= maxEmojiSuggestResults {
			break
		}
	}

	out := make([]composerSuggestItem, 0, maxEmojiSuggestResults)
	appendCapped := func(items []composerSuggestItem) {
		if rem := maxEmojiSuggestResults - len(out); rem > 0 {
			if len(items) > rem {
				items = items[:rem]
			}
			out = append(out, items...)
		}
	}
	appendCapped(customExact)
	appendCapped(customPrefix)
	appendCapped(customOther)
	appendCapped(unicodeExact)
	appendCapped(unicodeSearch)
	return out
}

func (a *App) composerSuggestLeading(itemFn func() composerSuggestItem) core.Node {
	return core.Group{
		core.Show{
			When: func() bool { return itemFn().HasAvatar },
			Then: func(avCx *core.Scope) core.Node {
				return core.Show{
					When: func() bool { return itemFn().IsSpace },
					Then: func(cx *core.Scope) core.Node {
						return a.adwAvatar(
							cx,
							func() id.ContentURIString { return itemFn().AvatarMXC },
							func() string { return itemFn().AvatarAbbr },
							func() int { return itemFn().AvatarColor },
							uiPt(24),
							uiPt(6),
							uiPt(10),
						)
					},
					Else: func(cx *core.Scope) core.Node {
						return a.adwAvatar(
							cx,
							func() id.ContentURIString { return itemFn().AvatarMXC },
							func() string { return itemFn().AvatarAbbr },
							func() int { return itemFn().AvatarColor },
							uiPt(24),
							uiPt(999),
							uiPt(10),
						)
					},
				}
			},
		},
		core.Show{
			When: func() bool { return !itemFn().HasAvatar && itemFn().EmojiGlyph != "" },
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Width:          core.Pt(uiPt(24)),
						Height:         core.Pt(uiPt(24)),
						FlexShrink:     core.NoShrink,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return itemFn().EmojiGlyph },
							Style:       core.Style{FontSize: uiPt(18), LineHeight: uiPt(22)},
						},
					},
				}
			},
		},
		core.Show{
			When: func() bool { return !itemFn().HasAvatar && itemFn().EmojiGlyph == "" && itemFn().EmoteMXC != "" },
			Then: func(emCx *core.Scope) core.Node {
				image := a.trackMedia(emCx, func() media.Ref {
					it := itemFn()
					return media.Ref{MXC: it.EmoteMXC, MIME: it.EmoteMIME, Use: media.Emoji, Size: customEmojiThumbMaxEdge}
				}, nil)
				return image.View(mediaViewSpec{
					Fit:    core.Contain,
					Style:  core.Style{Width: core.Pt(uiPt(24)), Height: core.Pt(uiPt(24)), FlexShrink: core.NoShrink},
					Failed: a.mediaFailedIcon(uiPt(14)),
					Placeholder: func(*core.Scope) core.Node {
						return core.Icon{
							SVG:   lucide.Image(),
							Style: core.Style{FontSize: uiPt(14), Color: theme.ColorTextMuted},
						}
					},
				})
			},
		},
		core.Show{
			When: func() bool {
				it := itemFn()
				return !it.HasAvatar && it.EmojiGlyph == "" && it.EmoteMXC == "" && it.Icon != nil
			},
			Then: func(*core.Scope) core.Node {
				return core.Icon{
					SVG: itemFn().Icon(),
					Style: core.Style{
						FontSize:   uiPt(14),
						Color:      theme.ColorTextSecondary,
						FlexShrink: core.NoShrink,
					},
				}
			},
		},
	}
}
