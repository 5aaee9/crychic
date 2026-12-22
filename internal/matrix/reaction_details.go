// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"slices"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// ReactionSender identifies a user who reacted with a given key on a message.
type ReactionSender struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
}

// ReactionDetails summarizes who reacted with a key on a message and any
// discovered MSC4459 / local image pack metadata for custom mxc:// reactions.
type ReactionDetails struct {
	Key        string
	Senders    []ReactionSender
	SourcePack *ImageSourcePackRef
	InPersonal bool
	Subscribed bool
}

// GetReactionDetails returns the users who reacted with key on (roomID, eventID)
// plus MSC4459 / local image pack status for custom mxc:// reactions.
func (s *Service) GetReactionDetails(ctx context.Context, roomID id.RoomID, eventID id.EventID, key string) ReactionDetails {
	out := ReactionDetails{Key: key}
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" || eventID == "" || key == "" {
		return out
	}

	evts, err := s.client.DB.Event.GetRelatedEvents(ctx, roomID, eventID, event.RelAnnotation, event.EventReaction.Type)
	if err != nil {
		return out
	}

	isCustom := strings.HasPrefix(key, "mxc://")
	seen := make(map[id.UserID]struct{})
	for _, ev := range evts {
		if ev == nil || ev.RedactedBy != "" || ev.Sender == "" {
			continue
		}
		raw := ev.Content
		if len(ev.Decrypted) > 0 {
			raw = ev.Decrypted
		}
		var rc struct {
			RelatesTo struct {
				Key string `json:"key"`
			} `json:"m.relates_to"`
		}
		if json.Unmarshal(raw, &rc) != nil || rc.RelatesTo.Key != key {
			continue
		}
		if isCustom && out.SourcePack == nil {
			if ref := ParseImageSourcePack(raw, key); ref != nil {
				out.SourcePack = ref
			}
		}
		if _, dup := seen[ev.Sender]; dup {
			continue
		}
		seen[ev.Sender] = struct{}{}
		ud := s.GetUserDetails(ctx, ev.Sender, roomID)
		sender := ReactionSender{
			UserID:      ev.Sender,
			DisplayName: string(ev.Sender),
			Abbr:        state.AbbrFor(string(ev.Sender)),
			ColorIndex:  state.ColorIndexFor(string(ev.Sender)),
		}
		if ud != nil {
			sender.DisplayName = ud.DisplayName
			sender.Abbr = ud.Abbr
			sender.AvatarMXC = ud.AvatarMXC
			sender.ColorIndex = ud.ColorIndex
		}
		out.Senders = append(out.Senders, sender)
	}

	if !isCustom {
		return out
	}

	mxc := id.ContentURIString(key)
	packs := s.GetCustomEmojiPacks(ctx, roomID)
	for _, p := range packs {
		for _, em := range p.Emojis {
			if em.URL != mxc {
				continue
			}
			if p.ID == "user" {
				out.InPersonal = true
			}
			if p.RoomID != "" && out.SourcePack == nil {
				out.SourcePack = &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}

	if out.SourcePack != nil && s.client.Account != nil && s.client.Account.UserID != "" {
		watched := ParseImagePackRooms(s.cachedImagePackAccountData(ctx, accountDataImagePackRooms, accountDataEmoteRooms))
		out.Subscribed = slices.Contains(watched[out.SourcePack.RoomID], out.SourcePack.StateKey)
	}

	return out
}

// GetStickerEventDetails inspects a received m.sticker event to find any
// MSC4459 or local room pack source and whether the sticker is already saved
// in the user's personal pack or subscribed globally.
func (s *Service) GetStickerEventDetails(ctx context.Context, roomID id.RoomID, eventID id.EventID, mxc id.ContentURIString) ReactionDetails {
	out := ReactionDetails{Key: string(mxc)}
	if s == nil || s.client == nil || s.client.DB == nil || !strings.HasPrefix(string(mxc), "mxc://") {
		return out
	}
	if roomID != "" && eventID != "" {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil && ev != nil {
			raw := ev.Content
			if len(ev.Decrypted) > 0 {
				raw = ev.Decrypted
			}
			if ref := ParseImageSourcePack(raw, string(mxc)); ref != nil {
				out.SourcePack = ref
			}
		}
	}

	packs := s.GetStickerPacks(ctx, roomID)
	for _, p := range packs {
		for _, em := range p.Emojis {
			if em.URL != mxc {
				continue
			}
			if p.ID == "user" {
				out.InPersonal = true
			}
			if p.RoomID != "" && out.SourcePack == nil {
				out.SourcePack = &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}

	if out.SourcePack != nil && s.client.Account != nil && s.client.Account.UserID != "" {
		watched := ParseImagePackRooms(s.cachedImagePackAccountData(ctx, accountDataImagePackRooms, accountDataEmoteRooms))
		out.Subscribed = slices.Contains(watched[out.SourcePack.RoomID], out.SourcePack.StateKey)
	}

	return out
}
