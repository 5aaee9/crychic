// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
	"crychic/internal/state"
)

var (
	accountDataUserEmotes     = event.Type{Type: msc.UserImagePack.Unstable, Class: event.AccountDataEventType}
	accountDataLegacyPack     = event.Type{Type: msc.LegacyUserImagePack.Unstable, Class: event.AccountDataEventType}
	accountDataImagePackRooms = event.Type{Type: msc.ImagePackRooms.Stable, Class: event.AccountDataEventType}
	accountDataEmoteRooms     = event.Type{Type: msc.ImagePackRooms.Unstable, Class: event.AccountDataEventType}

	stateImagePack  = event.Type{Type: msc.RoomImagePack.Stable, Class: event.StateEventType}
	stateRoomEmotes = event.Type{Type: msc.RoomImagePack.Unstable, Class: event.StateEventType}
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

// findCustomEmojiSourcePack searches locally known room packs for mxc and
// returns an MSC4459 reference if found.
func (s *Service) findCustomEmojiSourcePack(ctx context.Context, roomID id.RoomID, mxc id.ContentURIString) *ImageSourcePackRef {
	if s == nil || !strings.HasPrefix(string(mxc), "mxc://") {
		return nil
	}
	packs := s.GetCustomEmojiPacks(ctx, roomID)
	for _, p := range packs {
		if p.RoomID == "" {
			continue
		}
		for _, em := range p.Emojis {
			if em.URL == mxc {
				return &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}
	return nil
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

// SubscribeToRoomPack joins ref.RoomID if needed and adds (ref.RoomID, ref.StateKey)
// to the user's globally enabled image pack rooms account data.
func (s *Service) SubscribeToRoomPack(ctx context.Context, ref ImageSourcePackRef) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.DB == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	if ref.RoomID == "" {
		return fmt.Errorf("missing pack room ID")
	}

	// Join the pack room first if not already joined.
	var joined bool
	s.store.WithRLock(func(st *state.Store) {
		_, joined = st.Rooms[ref.RoomID]
	})
	if !joined {
		req := &jsoncmd.JoinRoomParams{RoomIDOrAlias: string(ref.RoomID), Via: ref.Via}
		if _, err := s.client.API.JoinRoom(ctx, req); err != nil {
			return fmt.Errorf("join pack room: %w", err)
		}
	}

	return s.updateWatchedImagePacks(ctx, ref.RoomID, ref.StateKey, true)
}

// RoomEmotePackStatus describes an MSC2545 pack published in a room and whether
// it is currently watched globally by the user.
type RoomEmotePackStatus struct {
	StateKey  string
	Name      string
	AvatarMXC id.ContentURIString
	Count     int
	Watched   bool
}

// GetRoomEmotePacks returns the MSC2545 image packs published in roomID along
// with whether each pack is currently watched globally.
func (s *Service) GetRoomEmotePacks(ctx context.Context, roomID id.RoomID) []RoomEmotePackStatus {
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" || s.client.Account == nil {
		return nil
	}
	watched := ParseImagePackRooms(s.cachedImagePackAccountData(ctx, accountDataImagePackRooms, accountDataEmoteRooms))[roomID]
	evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	name, avatar := s.imagePackRoomDisplay(roomID)
	byKey := roomImagePackEvents(evts)
	var out []RoomEmotePackStatus
	for _, key := range sortedRoomImagePackKeys(byKey) {
		evt := byKey[key]
		if evt == nil || evt.RedactedBy != "" {
			continue
		}
		var raw rawImagePack
		if json.Unmarshal(evt.Content, &raw) != nil || len(raw.Images) == 0 {
			continue
		}
		displayName := strings.TrimSpace(raw.Pack.DisplayName)
		if displayName == "" {
			displayName = name
		}
		packAvatar := raw.Pack.AvatarURL
		if !validPackMXC(packAvatar) {
			packAvatar = avatar
		}
		out = append(out, RoomEmotePackStatus{StateKey: key.stateKey, Name: displayName, AvatarMXC: packAvatar, Count: len(raw.Images), Watched: slices.Contains(watched, key.stateKey)})
	}

	return out
}

// SetRoomPackWatched changes the user's global reference to a room pack.
func (s *Service) SetRoomPackWatched(ctx context.Context, roomID id.RoomID, stateKey string, watched bool) error {
	if watched {
		return s.SubscribeToRoomPack(ctx, ImageSourcePackRef{RoomID: roomID, StateKey: stateKey})
	}
	return s.updateWatchedImagePacks(ctx, roomID, stateKey, false)
}

func (s *Service) updateWatchedImagePacks(ctx context.Context, roomID id.RoomID, stateKey string, watched bool) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.Account == nil {
		return mxerr.ErrClientUnavailable
	}
	s.imagePackWatchMu.Lock()
	defer s.imagePackWatchMu.Unlock()
	return s.updateAccountData(ctx, accountDataImagePackRooms.Type, func(raw jsontext.Value) (any, bool, error) {
		if len(raw) == 0 {
			err := s.client.Client.GetAccountData(ctx, accountDataEmoteRooms.Type, &raw)
			if err != nil && !errors.Is(err, mautrix.MNotFound) {
				return nil, false, err
			}
		}
		return changeImagePackReference(raw, roomID, stateKey, watched)
	})
}

func changeImagePackReference(raw jsontext.Value, roomID id.RoomID, stateKey string, watched bool) (any, bool, error) {
	doc := make(map[string]jsontext.Value)
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil, false, err
		}
		if doc == nil {
			return nil, false, errors.New("invalid image pack account data")
		}
	}
	var refs rawImagePackRooms
	if rawRooms := doc["rooms"]; len(rawRooms) != 0 {
		if err := json.Unmarshal(rawRooms, &refs.Rooms); err != nil {
			return nil, false, err
		}
	}
	if refs.Rooms == nil {
		refs.Rooms = make(map[id.RoomID]map[string]jsontext.Value)
	}
	roomRefs := refs.Rooms[roomID]
	_, exists := roomRefs[stateKey]
	if exists == watched {
		return nil, false, nil
	}
	if watched {
		if roomRefs == nil {
			roomRefs = make(map[string]jsontext.Value)
			refs.Rooms[roomID] = roomRefs
		}
		roomRefs[stateKey] = jsontext.Value("{}")
	} else {
		delete(roomRefs, stateKey)
		if len(roomRefs) == 0 {
			delete(refs.Rooms, roomID)
		}
	}
	rooms, err := json.Marshal(refs.Rooms)
	if err != nil {
		return nil, false, err
	}
	doc["rooms"] = rooms
	return doc, true, nil
}
