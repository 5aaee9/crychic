// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/pronouns"
	"crychic/internal/matrix/roomstate"
	"crychic/internal/state"
)

// OwnRoomProfile describes the signed-in user's per-room display name and
// avatar alongside their account-level defaults.
type OwnRoomProfile struct {
	UserID             id.UserID
	DisplayName        string
	AvatarMXC          id.ContentURIString
	AccountDisplayName string
	AccountAvatarMXC   id.ContentURIString
}

// MatchesAccount reports whether this room's profile matches the account's
// default display name and avatar.
func (p OwnRoomProfile) MatchesAccount() bool {
	return p.DisplayName == p.AccountDisplayName && p.AvatarMXC == p.AccountAvatarMXC
}

// EffectiveDisplayName returns the room display name when set, or the user ID.
func (p OwnRoomProfile) EffectiveDisplayName() string {
	if p.DisplayName != "" {
		return p.DisplayName
	}
	return string(p.UserID)
}

func normalizeProfileDisplayName(uid id.UserID, name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == string(uid) {
		return ""
	}
	return trimmed
}

func parseRoomAvatarURI(raw string) (id.ContentURIString, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\n\r") || !strings.HasPrefix(trimmed, "mxc://") {
		return "", false
	}
	uri := id.ContentURIString(trimmed)
	parsed, err := uri.Parse()
	if err != nil || parsed.Homeserver == "" || parsed.FileID == "" {
		return "", false
	}
	return uri, true
}

// GetOwnRoomProfile returns the current user's display name and avatar in
// roomID together with their account defaults from local state.
func (s *Service) GetOwnRoomProfile(ctx context.Context, roomID id.RoomID) OwnRoomProfile {
	if s == nil {
		return OwnRoomProfile{}
	}
	self := s.selfUserID()
	if self == "" && s.client != nil && s.client.Account != nil {
		self = s.client.Account.UserID
	}
	p := OwnRoomProfile{UserID: self}
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			p.AccountDisplayName = normalizeProfileDisplayName(self, st.Account.DisplayName)
			p.AccountAvatarMXC = st.Account.AvatarMXC
		})
	}
	if roomID == "" || self == "" {
		return p
	}

	if meta, ok := s.roomState.Member(roomID, self); ok {
		p.DisplayName = meta.DisplayName
		p.AvatarMXC = meta.AvatarMXC
		return p
	}

	if s.client != nil && s.client.DB != nil {
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(self)); err == nil && evt != nil && len(evt.Content) > 0 {
			var mc event.MemberEventContent
			if json.Unmarshal(evt.Content, &mc) == nil {
				p.DisplayName = mc.Displayname
				p.AvatarMXC = mc.AvatarURL
				return p
			}
		}
	}

	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Members[roomID] {
				if m.UserID == self {
					if m.DisplayName != string(self) {
						p.DisplayName = m.DisplayName
					}
					p.AvatarMXC = m.AvatarMXC
					break
				}
			}
		})
	}
	return p
}

// SetOwnRoomDisplayName sets or clears the current user's display name in roomID.
func (s *Service) SetOwnRoomDisplayName(ctx context.Context, roomID id.RoomID, displayName string) error {
	trimmed := strings.TrimSpace(displayName)
	return s.updateOwnRoomProfile(ctx, roomID, &trimmed, nil)
}

// SetOwnRoomAvatar uploads an unencrypted image and sets it as the current
// user's avatar in roomID.
func (s *Service) SetOwnRoomAvatar(ctx context.Context, roomID id.RoomID, filePath, filename, mimeHint string) (id.ContentURIString, error) {
	if s == nil || s.client == nil || s.client.Client == nil || s.media == nil || roomID == "" {
		return "", mxerr.ErrClientUnavailable
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return "", fmt.Errorf("upload room avatar: %w", err)
	}
	if err := s.SetOwnRoomAvatarURL(ctx, roomID, uploaded.MXC); err != nil {
		return "", err
	}
	return uploaded.MXC, nil
}

// SetOwnRoomAvatarURL sets or clears the current user's avatar_url in roomID.
func (s *Service) SetOwnRoomAvatarURL(ctx context.Context, roomID id.RoomID, mxc id.ContentURIString) error {
	if mxc != "" {
		parsed, ok := parseRoomAvatarURI(string(mxc))
		if !ok {
			return &CommandError{Kind: CmdErrUsage, Cmd: "myroomavatar"}
		}
		mxc = parsed
	}
	return s.updateOwnRoomProfile(ctx, roomID, nil, &mxc)
}

// ClearOwnRoomAvatar removes the current user's avatar_url in roomID.
func (s *Service) ClearOwnRoomAvatar(ctx context.Context, roomID id.RoomID) error {
	return s.SetOwnRoomAvatarURL(ctx, roomID, "")
}

func (s *Service) RefreshOwnAccountProfile(ctx context.Context) (OwnRoomProfile, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return OwnRoomProfile{}, mxerr.ErrClientUnavailable
	}
	self := s.selfUserID()
	if self == "" && s.client.Account != nil {
		self = s.client.Account.UserID
	}
	if self == "" {
		return OwnRoomProfile{}, mxerr.ErrNotLoggedIn
	}

	var accName string
	var accAvatar id.ContentURIString
	s.profiles.ownMu.Lock()
	defer s.profiles.ownMu.Unlock()
	resp, err := s.client.Client.GetProfile(ctx, self)
	if err != nil {
		if !errors.Is(err, mautrix.MNotFound) {
			return OwnRoomProfile{}, err
		}
	} else if resp != nil {
		accName = strings.TrimSpace(resp.DisplayName)
		accAvatar = resp.AvatarURL.CUString()
	}

	if s.store != nil {
		s.store.WithTrackedLock(func(st *state.Store) {
			if st.Account.UserID != self || ctx.Err() != nil {
				return
			}
			if accName != "" {
				st.Account.DisplayName = accName
			} else {
				st.Account.DisplayName = string(self)
			}
			st.Account.AvatarMXC = accAvatar
			st.MarkDirtyLocked(state.DomainAccount)
		})
	}

	s.storeProfile(self, userProfile{displayName: &accName, avatarMXC: &accAvatar})
	s.notify()
	return OwnRoomProfile{
		UserID:             self,
		DisplayName:        accName,
		AvatarMXC:          accAvatar,
		AccountDisplayName: accName,
		AccountAvatarMXC:   accAvatar,
	}, nil
}

// ResetOwnRoomProfile copies the current user's account display name and avatar
// into their m.room.member state event for roomID.
func (s *Service) ResetOwnRoomProfile(ctx context.Context, roomID id.RoomID) (OwnRoomProfile, error) {
	if s == nil || s.client == nil || s.client.Client == nil || roomID == "" {
		return OwnRoomProfile{}, mxerr.ErrClientUnavailable
	}
	p, err := s.RefreshOwnAccountProfile(ctx)
	if err != nil {
		return OwnRoomProfile{}, err
	}
	return p, s.updateOwnRoomProfile(ctx, roomID, &p.DisplayName, &p.AvatarMXC)
}

func (s *Service) updateOwnRoomProfile(ctx context.Context, roomID id.RoomID, displayName *string, avatarURL *id.ContentURIString) error {
	if s == nil || s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	self := s.selfUserID()
	if self == "" && s.client.Account != nil {
		self = s.client.Account.UserID
	}
	if self == "" {
		return mxerr.ErrNotLoggedIn
	}

	// Synapse restores account defaults for omitted fields. // compat(synapse)
	content := map[string]any{"displayname": nil, "avatar_url": nil}
	if s.client.DB != nil {
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(self)); err == nil && evt != nil && len(evt.Content) > 0 {
			_ = json.Unmarshal(evt.Content, &content)
		}
	} else if s.client.ClientStore != nil {
		if existing, err := s.client.ClientStore.GetMember(ctx, roomID, self); err == nil && existing != nil && existing.Membership == event.MembershipJoin {
			if existing.Displayname != "" {
				content["displayname"] = existing.Displayname
			}
			if existing.AvatarURL != "" {
				content["avatar_url"] = string(existing.AvatarURL)
			}
		}
	}
	// Restricted rooms attach join_authorised_via_users_server when joining;
	// homeservers reject re-sending it on subsequent profile updates.
	delete(content, "join_authorised_via_users_server")
	content["membership"] = string(event.MembershipJoin)

	// Prefer the in-memory cache for displayname and avatar_url when present so
	// rapid sequential edits do not clobber each other before sync echoes back.
	if cached, ok := s.roomState.Member(roomID, self); ok {
		content["displayname"] = nullableString(cached.DisplayName)
		content["avatar_url"] = nullableString(string(cached.AvatarMXC))
	}

	if displayName != nil {
		content["displayname"] = nullableString(*displayName)
	}
	if avatarURL != nil {
		content["avatar_url"] = nullableString(string(*avatarURL))
	}

	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StateMember, string(self), content); err != nil {
		return err
	}

	finalName, _ := content["displayname"].(string)
	finalAvatarRaw, _ := content["avatar_url"].(string)
	finalPronouns := pronouns.FromMap(content)
	s.applyOwnRoomProfileLocal(roomID, self, finalName, id.ContentURIString(finalAvatarRaw), finalPronouns)
	return nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Service) applyOwnRoomProfileLocal(roomID id.RoomID, self id.UserID, displayName string, avatarMXC id.ContentURIString, memberPronouns string) {
	var storeEncrypted bool
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				storeEncrypted = r.IsEncrypted
			}
		})
	}

	rebuilt, hadMembers := s.roomState.SetMember(roomID, self, roomstate.Member{
		DisplayName: displayName,
		AvatarMXC:   avatarMXC,
		Pronouns:    memberPronouns,
		Membership:  string(event.MembershipJoin),
	}, storeEncrypted)

	if s.store != nil {
		s.store.WithTrackedLock(func(st *state.Store) {
			if hadMembers {
				st.Members[roomID] = rebuilt
				if r, ok := st.Rooms[roomID]; ok && len(rebuilt) > 0 && r.MemberCount != len(rebuilt) {
					r.MemberCount = len(rebuilt)
					st.MarkDirtyLocked(state.DomainRoomList)
				}
			} else if existing := st.Members[roomID]; len(existing) > 0 {
				effName := displayName
				if effName == "" {
					effName = string(self)
				}
				updated := append([]state.Member(nil), existing...)
				found := false
				for i := range updated {
					if updated[i].UserID == self {
						updated[i].DisplayName = effName
						updated[i].Abbr = state.AbbrFor(effName)
						updated[i].AvatarMXC = avatarMXC
						found = true
						break
					}
				}
				if found {
					roomstate.SortMembers(updated)
					st.Members[roomID] = updated
				}
			}
			st.MembersRev[roomID]++
			s.backfillTimelineProfilesLocked(st, roomID)
			st.MarkRoomDirtyLocked(roomID, state.DomainMembers)
		})
	}
	s.notify()
}
