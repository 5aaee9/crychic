// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/mxrich"
	"crychic/internal/state"
)

// RoomSettingsCaps reports which room settings the current user can modify.
type RoomSettingsCaps struct {
	CanEditName        bool
	CanEditTopic       bool
	CanEditAvatar      bool
	CanEditBanner      bool
	CanEditJoinRule    bool
	CanEditGuestAccess bool
	CanEditAliases     bool
	CanEditVisibility  bool
	CanEditPowerLevels bool
	CanUpgrade         bool
	// CanSetPolicyServer is permission to name the room's MSC4284 policy
	// server.
	CanSetPolicyServer bool
}

// CanEditAny reports whether the current user can change any room setting.
func (c RoomSettingsCaps) CanEditAny() bool {
	return c.CanEditName || c.CanEditTopic || c.CanEditAvatar ||
		c.CanEditJoinRule || c.CanEditGuestAccess || c.CanEditAliases || c.CanEditVisibility ||
		c.CanEditPowerLevels || c.CanUpgrade || c.CanSetPolicyServer
}

// GetRoomSettingsCaps computes the current user's room-settings permissions in roomID.
func (s *Service) GetRoomSettingsCaps(ctx context.Context, roomID id.RoomID) RoomSettingsCaps {
	if roomID == "" {
		return RoomSettingsCaps{}
	}
	selfID := s.selfUserID()
	if selfID == "" {
		return RoomSettingsCaps{}
	}
	pl := s.roomState.PowerLevels(ctx, roomID)
	if pl == nil {
		return RoomSettingsCaps{}
	}
	own := pl.GetUserLevel(selfID)
	canState := func(evType event.Type) bool {
		return own >= pl.GetEventLevel(evType)
	}
	canEditBanner := true
	for _, typ := range msc.RoomBanner.Writes() {
		canEditBanner = canEditBanner && canState(roomBannerType(typ))
	}
	return RoomSettingsCaps{
		CanEditName:        canState(event.StateRoomName),
		CanEditTopic:       canState(event.StateTopic),
		CanEditAvatar:      canState(event.StateRoomAvatar),
		CanEditBanner:      canEditBanner,
		CanEditGuestAccess: canState(event.StateGuestAccess),
		CanEditJoinRule:    canState(event.StateJoinRules),
		CanEditAliases:     canState(event.StateCanonicalAlias),
		CanEditVisibility:  canState(event.StateCanonicalAlias),
		CanEditPowerLevels: canState(event.StatePowerLevels),
		CanUpgrade:         canState(event.StateTombstone),
		CanSetPolicyServer: canState(roomPolicyType()),
	}
}

// RoomJoinRule returns roomID's cached or stored join rule.
func (s *Service) RoomJoinRule(roomID id.RoomID) event.JoinRule {
	if s == nil || s.roomState == nil || roomID == "" {
		return ""
	}
	return s.roomState.JoinRule(roomID)
}

// GetRoomJoinRuleRaw returns the raw Matrix join rule for roomID.
func (s *Service) GetRoomJoinRuleRaw(ctx context.Context, roomID id.RoomID) event.JoinRule {
	if roomID == "" {
		return event.JoinRuleInvite
	}
	if rule, _, _ := s.roomState.Pending(roomID); rule != "" {
		return rule
	}
	if s.client == nil || s.client.DB == nil {
		return event.JoinRuleInvite
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		return event.JoinRuleInvite
	}
	var c event.JoinRulesEventContent
	if err := json.Unmarshal(evt.Content, &c); err != nil || c.JoinRule == "" {
		return event.JoinRuleInvite
	}
	return c.JoinRule
}

// SetRoomName updates a room's m.room.name state event.
func (s *Service) SetRoomName(ctx context.Context, roomID id.RoomID, name string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	trimmed := strings.TrimSpace(name)
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateRoomName, "", &event.RoomNameEventContent{
		Name: trimmed,
	}); err != nil {
		return err
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil && trimmed != "" {
			r.Name = trimmed
			r.Abbr = state.AbbrFor(trimmed)
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// SetRoomTopic updates a room's m.room.topic state event (including MSC3765
// rich text when the topic contains formatting).
func (s *Service) SetRoomTopic(ctx context.Context, roomID id.RoomID, topic mxrich.Draft) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	packs := s.GetCustomEmojiPacks(ctx, roomID)
	content := BuildTopicEventContent(topic, packs...)
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateTopic, "", content); err != nil {
		return err
	}
	preview := RoomTopicFromInput(topic, packs...)
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.Topic = preview.Plain
			r.TopicHTML = preview.HTML
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// SetRoomAvatar uploads an image file and sets it as the room's m.room.avatar.
func (s *Service) SetRoomAvatar(ctx context.Context, roomID id.RoomID, filePath, filename, mimeHint string) error {
	if s.client == nil || s.client.Client == nil || s.media == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return fmt.Errorf("upload avatar: %w", err)
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateRoomAvatar, "", &event.RoomAvatarEventContent{
		URL: uploaded.MXC,
	}); err != nil {
		return err
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.AvatarMXC = uploaded.MXC
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// ClearRoomAvatar clears a room's m.room.avatar state event.
func (s *Service) ClearRoomAvatar(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateRoomAvatar, "", &event.RoomAvatarEventContent{}); err != nil {
		return err
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.AvatarMXC = ""
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// SetRoomJoinRule updates a room's m.room.join_rules state event.
func (s *Service) SetRoomJoinRule(ctx context.Context, roomID id.RoomID, rule event.JoinRule) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	content := event.JoinRulesEventContent{JoinRule: rule}
	// Preserve existing allow rules when switching to restricted / knock_restricted.
	if rule == event.JoinRuleRestricted || rule == event.JoinRuleKnockRestricted {
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, ""); err == nil && evt != nil && len(evt.Content) > 0 {
			var prev event.JoinRulesEventContent
			if json.Unmarshal(evt.Content, &prev) == nil && len(prev.Allow) > 0 {
				content.Allow = prev.Allow
			}
		}
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateJoinRules, "", &content); err != nil {
		return err
	}
	s.roomState.SetJoinRule(roomID, rule)
	s.notify()
	return nil
}

// GetRoomDirectoryVisibility queries whether roomID is listed in the homeserver's public room directory.
func (s *Service) GetRoomDirectoryVisibility(ctx context.Context, roomID id.RoomID) (bool, error) {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return false, mxerr.ErrClientUnavailable
	}
	resp, err := s.client.API.GetRoomVisibility(ctx, &jsoncmd.GetRoomVisibilityInDirectoryParams{
		RoomID: roomID,
	})
	if err != nil {
		return false, err
	}
	return resp.Visibility == mautrix.RoomDirectoryVisibilityPublic, nil
}

// SetRoomDirectoryVisibility publishes or unpublishes roomID in the homeserver's public room directory.
func (s *Service) SetRoomDirectoryVisibility(ctx context.Context, roomID id.RoomID, public bool) error {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	vis := mautrix.RoomDirectoryVisibilityPrivate
	if public {
		vis = mautrix.RoomDirectoryVisibilityPublic
	}
	return s.client.API.PublishRoom(ctx, &jsoncmd.PublishRoomParams{
		RoomID:     roomID,
		Visibility: vis,
	})
}

// AddRoomAlias creates a room alias on the homeserver and adds it to m.room.canonical_alias.
func (s *Service) AddRoomAlias(ctx context.Context, roomID id.RoomID, alias id.RoomAlias, setCanonical bool) error {
	if s.client == nil || s.client.API == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	a := id.RoomAlias(strings.TrimSpace(string(alias)))
	if !strings.HasPrefix(string(a), "#") || !strings.Contains(string(a), ":") {
		return fmt.Errorf("enter a full room alias (e.g. #room:example.org)")
	}
	if err := s.client.API.CreateAlias(ctx, &jsoncmd.CreateAliasParams{
		RoomID: roomID,
		Alias:  a,
	}); err != nil {
		return err
	}
	var cur event.CanonicalAliasEventContent
	_ = s.client.Client.StateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur)
	if setCanonical || cur.Alias == "" {
		if cur.Alias != "" && cur.Alias != a {
			cur.AltAliases = appendUniqueAlias(cur.AltAliases, cur.Alias)
		}
		cur.Alias = a
		cur.AltAliases = removeAliasFromSlice(cur.AltAliases, a)
	} else if cur.Alias != a {
		cur.AltAliases = appendUniqueAlias(cur.AltAliases, a)
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur); err != nil {
		return err
	}
	s.recordCanonicalAlias(roomID, cur)
	return nil
}

// RemoveRoomAlias removes an alias from m.room.canonical_alias and deletes it from the homeserver.
func (s *Service) RemoveRoomAlias(ctx context.Context, roomID id.RoomID, alias id.RoomAlias) error {
	if s.client == nil || s.client.API == nil || s.client.Client == nil || roomID == "" || alias == "" {
		return mxerr.ErrClientUnavailable
	}
	var cur event.CanonicalAliasEventContent
	_ = s.client.Client.StateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur)
	if cur.Alias == alias {
		if len(cur.AltAliases) > 0 {
			cur.Alias = cur.AltAliases[0]
			cur.AltAliases = cur.AltAliases[1:]
		} else {
			cur.Alias = ""
		}
	} else {
		cur.AltAliases = removeAliasFromSlice(cur.AltAliases, alias)
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur); err != nil {
		return err
	}
	_ = s.client.API.DeleteAlias(ctx, &jsoncmd.DeleteAliasParams{Alias: alias})
	s.recordCanonicalAlias(roomID, cur)
	return nil
}

// SetRoomCanonicalAlias promotes alias to the room's primary canonical alias.
func (s *Service) SetRoomCanonicalAlias(ctx context.Context, roomID id.RoomID, alias id.RoomAlias) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || alias == "" {
		return mxerr.ErrClientUnavailable
	}
	var cur event.CanonicalAliasEventContent
	_ = s.client.Client.StateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur)
	if cur.Alias != "" && cur.Alias != alias {
		cur.AltAliases = appendUniqueAlias(cur.AltAliases, cur.Alias)
	}
	cur.Alias = alias
	cur.AltAliases = removeAliasFromSlice(cur.AltAliases, alias)
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateCanonicalAlias, "", &cur); err != nil {
		return err
	}
	s.recordCanonicalAlias(roomID, cur)
	return nil
}

func (s *Service) recordCanonicalAlias(roomID id.RoomID, cur event.CanonicalAliasEventContent) {
	saved := event.CanonicalAliasEventContent{
		Alias:      cur.Alias,
		AltAliases: slices.Clone(cur.AltAliases),
	}
	s.roomState.SetCanonicalAlias(roomID, saved)
	if s.store != nil {
		s.store.WithTrackedLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				r.CanonicalAlias = saved.Alias
				st.MarkDirtyLocked(state.DomainRoomList)
			}
		})
	}
	s.notify()
}

// UpgradeRoomVersion upgrades roomID to newVersion and returns the replacement room ID.
func (s *Service) UpgradeRoomVersion(ctx context.Context, roomID id.RoomID, newVersion id.RoomVersion) (id.RoomID, error) {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	var create *event.CreateEventContent
	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil {
		create = dbRoom.CreationContent
	}
	resp, err := s.client.API.UpgradeRoom(ctx, &jsoncmd.UpgradeRoomParams{
		RoomID:         roomID,
		ReqUpgradeRoom: upgradeRoomRequest(newVersion, create),
	})
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", fmt.Errorf("upgrade room: empty response")
	}
	return resp.ReplacementRoom, nil
}

// upgradeRoomRequest carries the old room's additional creators over, since
// servers do not copy them into the replacement room.
func upgradeRoomRequest(newVersion id.RoomVersion, create *event.CreateEventContent) *mautrix.ReqUpgradeRoom {
	req := &mautrix.ReqUpgradeRoom{NewVersion: newVersion}
	if create != nil && newVersion.PrivilegedRoomCreators() {
		req.AdditionalCreators = create.AdditionalCreators
	}
	return req
}

func appendUniqueAlias(list []id.RoomAlias, a id.RoomAlias) []id.RoomAlias {
	for _, existing := range list {
		if existing == a {
			return list
		}
	}
	return append(list, a)
}

func removeAliasFromSlice(list []id.RoomAlias, target id.RoomAlias) []id.RoomAlias {
	out := make([]id.RoomAlias, 0, len(list))
	for _, a := range list {
		if a != target {
			out = append(out, a)
		}
	}
	return out
}

func (s *Service) GetRoomGuestAccess(ctx context.Context, roomID id.RoomID) event.GuestAccess {
	if roomID == "" {
		return ""
	}
	var c event.GuestAccessEventContent
	if s.client != nil && s.client.DB != nil {
		evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateGuestAccess, "")
		if err == nil && evt != nil && json.Unmarshal(evt.Content, &c) == nil && c.GuestAccess != "" {
			return c.GuestAccess
		}
	}
	return event.GuestAccessForbidden
}
func (s *Service) SetRoomGuestAccess(ctx context.Context, roomID id.RoomID, access event.GuestAccess) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	if access != event.GuestAccessCanJoin && access != event.GuestAccessForbidden {
		return fmt.Errorf("invalid guest access %q", access)
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateGuestAccess, "", &event.GuestAccessEventContent{GuestAccess: access}); err != nil {
		return err
	}
	s.notify()
	return nil
}
