// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/roomstate"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
	"crychic/internal/state"
)

// RoomDetails holds rich Matrix room or space metadata sourced from hicli's
// local state database and in-memory store.
type RoomDetails struct {
	ID        id.RoomID
	IsSpace   bool
	Name      string
	Abbr      string
	Topic     string
	TopicHTML string
	AvatarMXC id.ContentURIString
	// BannerMXC is the MSC4221 banner of a joined room or space.
	BannerMXC  id.ContentURIString
	ColorIndex int

	CanonicalAlias id.RoomAlias
	AltAliases     []id.RoomAlias
	DMUserID       id.UserID

	JoinedMembers  int
	InvitedMembers int

	IsEncrypted   bool
	EncryptionAlg id.Algorithm

	JoinRule          event.JoinRule
	HistoryVisibility event.HistoryVisibility
	GuestAccess       event.GuestAccess
	RoomVersion       string
	Federated         bool
	HasFederateFlag   bool
	Creator           id.UserID
	CreatorName       string
	CreatorAvatarMXC  id.ContentURIString
	CreatedAt         time.Time
	YourPowerLevel    int
	HasYourRole       bool

	TombstoneBody        string
	TombstoneReplacement id.RoomID
	// TombstoneVia lists servers to join TombstoneReplacement through: the
	// server of the tombstone's sender, as the spec asks for room upgrades.
	TombstoneVia []string
	// Predecessor is the room this one was upgraded from, and
	// PredecessorVia the server of the create event's sender to join it
	// through.
	Predecessor    id.RoomID
	PredecessorVia []string

	// PolicyServer is the server name of the room's MSC4284 policy server,
	// empty when the room has none.
	PolicyServer string

	ChildRooms     int
	ChildSpaces    int
	ParentSpaces   []string
	ParentSpaceIDs []id.RoomID

	// Unjoined is true when previewing a room or space the user has not joined yet.
	Unjoined   bool
	JoinTarget string
	JoinVia    []string
	// Membership is the user's own membership in an unjoined room, such as
	// knock while a request to join waits for an answer.
	Membership event.Membership
	// WorldReadable reports that an unjoined room lets anyone read its
	// history; WorldReadableKnown is false until a summary said either way.
	WorldReadable      bool
	WorldReadableKnown bool
}

func (s *Service) applyPendingRoomDetails(roomID id.RoomID, d *RoomDetails) {
	rule, aliases, hasAliases := s.roomState.Pending(roomID)
	if rule != "" {
		d.JoinRule = rule
	}
	if hasAliases {
		d.CanonicalAlias = aliases.Alias
		d.AltAliases = slices.Clone(aliases.AltAliases)
	}
}

// GetRoomDetails aggregates room or space details from hicli's local database
// and the in-memory store without requiring extra network round-trips.
func (s *Service) GetRoomDetails(ctx context.Context, roomID id.RoomID) *RoomDetails {
	if roomID == "" {
		return nil
	}
	d := &RoomDetails{
		ID:         roomID,
		ColorIndex: state.ColorIndexFor(string(roomID)),
		Federated:  true,
	}

	var ownUser id.UserID
	var spaceEdgeChildren []id.RoomID
	hasStoreRoom := false
	s.store.WithRLock(func(st *state.Store) {
		ownUser = st.Account.UserID
		if r := st.TimelineRoomLocked(roomID); r != nil {
			hasStoreRoom = true
			d.IsSpace = r.IsSpace
			d.Name = r.Name
			d.Abbr = r.Abbr
			d.Topic = r.Topic
			d.TopicHTML = r.TopicHTML
			d.AvatarMXC = r.AvatarMXC
			d.CanonicalAlias = r.CanonicalAlias
			d.ColorIndex = r.ColorIndex
			d.DMUserID = r.DMUserID
			d.IsEncrypted = r.IsEncrypted
			d.JoinedMembers = r.MemberCount
		}
		if d.JoinedMembers == 0 {
			d.JoinedMembers = len(st.Members[roomID])
		}
		if children, ok := st.SpaceEdges[roomID]; ok {
			spaceEdgeChildren = append(spaceEdgeChildren, children...)
		}
		// Find parent spaces that reference this room.
		for spID, children := range st.SpaceEdges {
			for _, cid := range children {
				if cid == roomID {
					if sp, ok := st.Rooms[spID]; ok {
						d.ParentSpaceIDs = append(d.ParentSpaceIDs, spID)
						if sp.Name != "" {
							d.ParentSpaces = append(d.ParentSpaces, sp.Name)
						}
					}
					break
				}
			}
		}
	})

	if s.client == nil || s.client.DB == nil {
		s.applyPendingRoomDetails(roomID, d)
		return d
	}

	// 1. Read hicli's room row metadata.
	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil {
		if dbRoom.GetType() == event.RoomTypeSpace {
			d.IsSpace = true
		}
		if dbRoom.Name != nil && *dbRoom.Name != "" && d.Name == "" {
			d.Name = *dbRoom.Name
		}
		if !hasStoreRoom && dbRoom.Topic != nil && *dbRoom.Topic != "" {
			d.Topic = *dbRoom.Topic
		}
		if !hasStoreRoom && dbRoom.Avatar != nil && !dbRoom.Avatar.IsEmpty() && d.AvatarMXC == "" {
			d.AvatarMXC = dbRoom.Avatar.CUString()
		}
		if !hasStoreRoom && dbRoom.CanonicalAlias != nil && *dbRoom.CanonicalAlias != "" {
			d.CanonicalAlias = *dbRoom.CanonicalAlias
		}
		if dbRoom.DMUserID != nil && *dbRoom.DMUserID != "" {
			d.DMUserID = *dbRoom.DMUserID
		}
		if dbRoom.LazyLoadSummary != nil {
			if dbRoom.LazyLoadSummary.JoinedMemberCount != nil && *dbRoom.LazyLoadSummary.JoinedMemberCount > 0 {
				d.JoinedMembers = *dbRoom.LazyLoadSummary.JoinedMemberCount
			}
			if dbRoom.LazyLoadSummary.InvitedMemberCount != nil && *dbRoom.LazyLoadSummary.InvitedMemberCount > 0 {
				d.InvitedMembers = *dbRoom.LazyLoadSummary.InvitedMemberCount
			}
		}
		if dbRoom.EncryptionEvent != nil {
			d.IsEncrypted = true
			d.EncryptionAlg = dbRoom.EncryptionEvent.Algorithm
		}
		if dbRoom.CreationContent != nil {
			if dbRoom.CreationContent.RoomVersion != "" {
				d.RoomVersion = string(dbRoom.CreationContent.RoomVersion)
			}
			if dbRoom.CreationContent.Creator != "" {
				d.Creator = dbRoom.CreationContent.Creator
			}
			if dbRoom.CreationContent.Federate != nil {
				d.Federated = *dbRoom.CreationContent.Federate
				d.HasFederateFlag = true
			}
		}
		if dbRoom.Tombstone != nil {
			d.TombstoneBody = dbRoom.Tombstone.Body
			d.TombstoneReplacement = dbRoom.Tombstone.ReplacementRoom
		}
	}

	// 2. Read all non-member current state events from matrix.db.
	childIDs := make(map[id.RoomID]struct{}, len(spaceEdgeChildren))
	for _, cid := range spaceEdgeChildren {
		childIDs[cid] = struct{}{}
	}

	if evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID); err == nil {
		banners := make(map[string]id.ContentURIString, 2)
		for _, evt := range evts {
			if evt == nil || len(evt.Content) == 0 {
				continue
			}
			switch evt.Type {
			case msc.RoomBanner.Stable, msc.RoomBanner.Unstable:
				if evt.StateKey != nil && *evt.StateKey == "" {
					banners[evt.Type] = roomBannerFromContent(evt.Content)
				}
			case event.StateCreate.Type:
				var c event.CreateEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					if c.RoomVersion != "" {
						d.RoomVersion = string(c.RoomVersion)
					}
					if c.Creator != "" {
						d.Creator = c.Creator
					} else if d.Creator == "" && evt.Sender != "" {
						d.Creator = evt.Sender
					}
					if c.Federate != nil {
						d.Federated = *c.Federate
						d.HasFederateFlag = true
					}
					if c.Type == event.RoomTypeSpace {
						d.IsSpace = true
					}
					if p := c.GetPredecessor(); p.RoomID != "" {
						d.Predecessor = p.RoomID
						d.PredecessorVia = upgradeVia(evt.Sender)
					}
				}
				if !evt.Timestamp.IsZero() {
					d.CreatedAt = evt.Timestamp.Time
				}
			case event.StateCanonicalAlias.Type:
				var c event.CanonicalAliasEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					if c.Alias != "" {
						d.CanonicalAlias = c.Alias
					}
					if len(c.AltAliases) > 0 {
						d.AltAliases = c.AltAliases
					}
				}
			case event.StateTopic.Type:
				if evt.StateKey == nil || *evt.StateKey == "" {
					parsed := ParseRoomTopic(evt.Content)
					if (!hasStoreRoom || d.Topic == "") && parsed.Plain != "" {
						d.Topic = parsed.Plain
					}
					if parsed.HTML != "" && d.TopicHTML == "" {
						d.TopicHTML = parsed.HTML
					}
				}
			case event.StateJoinRules.Type:
				var c event.JoinRulesEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.JoinRule = c.JoinRule
				}
			case event.StateHistoryVisibility.Type:
				var c event.HistoryVisibilityEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.HistoryVisibility = c.HistoryVisibility
				}
			case event.StateGuestAccess.Type:
				var c event.GuestAccessEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.GuestAccess = c.GuestAccess
				}
			case event.StateEncryption.Type:
				var c event.EncryptionEventContent
				if json.Unmarshal(evt.Content, &c) == nil && c.Algorithm != "" {
					d.IsEncrypted = true
					d.EncryptionAlg = c.Algorithm
				}
			case event.StateTombstone.Type:
				var c event.TombstoneEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.TombstoneBody = c.Body
					d.TombstoneReplacement = c.ReplacementRoom
					d.TombstoneVia = upgradeVia(evt.Sender)
				}
			case event.StatePowerLevels.Type:
				// Computed below via roomPowerLevels so room v12+ creator power is respected.
			case event.StateSpaceChild.Type:
				if evt.StateKey != nil && *evt.StateKey != "" {
					var c event.SpaceChildEventContent
					if json.Unmarshal(evt.Content, &c) == nil && len(c.Via) > 0 {
						childIDs[id.RoomID(*evt.StateKey)] = struct{}{}
					}
				}
			}
		}
		for _, typ := range msc.RoomBanner.Reads() {
			if d.BannerMXC = banners[typ]; d.BannerMXC != "" {
				break
			}
		}
	}

	s.applyPendingRoomDetails(roomID, d)

	if policy, ok := s.RoomPolicyServer(ctx, roomID); ok {
		d.PolicyServer = policy.Server
	}

	if ownUser != "" {
		if pl := s.roomState.PowerLevels(ctx, roomID); pl != nil {
			d.YourPowerLevel = pl.GetUserLevel(ownUser)
			d.HasYourRole = true
		}
	}

	if d.IsSpace && len(childIDs) > 0 {
		s.store.WithRLock(func(st *state.Store) {
			for cid := range childIDs {
				if r, ok := st.Rooms[cid]; ok && r.IsSpace {
					d.ChildSpaces++
				} else {
					d.ChildRooms++
				}
			}
		})
	}

	if d.Creator != "" {
		if ud := s.GetUserDetails(ctx, d.Creator, roomID); ud != nil {
			d.CreatorName = ud.DisplayName
			d.CreatorAvatarMXC = ud.AvatarMXC
		}
	}

	if d.Name == "" {
		if d.CanonicalAlias != "" {
			d.Name = string(d.CanonicalAlias)
		} else {
			d.Name = string(roomID)
		}
	}
	if d.Abbr == "" {
		d.Abbr = state.AbbrFor(d.Name)
	}
	return d
}

// LeaveRoom leaves a Matrix room or space.
func (s *Service) LeaveRoom(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.API == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	_, err := s.client.API.LeaveRoom(ctx, &jsoncmd.LeaveRoomParams{RoomID: roomID})
	if err != nil {
		return classifyLeaveError(err)
	}
	if s.ServerCapabilities().ForgetForcedUponLeave {
		return s.client.PurgeLeftRoom(ctx, roomID)
	}
	return s.client.ArchiveLeftRoom(ctx, roomID)
}

// SetRoomFavourite adds or removes the Matrix m.favourite tag on roomID.
func (s *Service) SetRoomFavourite(ctx context.Context, roomID id.RoomID, fav bool) error {
	return s.SetRoomTag(ctx, roomID, event.RoomTagFavourite, fav)
}

// SetRoomLowPriority adds or removes the Matrix m.lowpriority tag on roomID.
func (s *Service) SetRoomLowPriority(ctx context.Context, roomID id.RoomID, low bool) error {
	return s.SetRoomTag(ctx, roomID, event.RoomTagLowPriority, low)
}

// maxRoomTagBytes is the Matrix limit on a tag name.
const maxRoomTagBytes = 255

// UserRoomTag returns the user-defined tag named name. ok is false when name
// is blank or the tag would exceed the Matrix length limit.
func UserRoomTag(name string) (tag event.RoomTag, ok bool) {
	name = strings.TrimSpace(name)
	tag = event.RoomTag("u." + name)
	return tag, name != "" && len(tag) <= maxRoomTagBytes
}

// SetRoomTag adds or removes tag on roomID. Adding it first removes its
// exclusive tag when the room has it; that removal is best effort.
func (s *Service) SetRoomTag(ctx context.Context, roomID id.RoomID, tag event.RoomTag, on bool) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	exclusive, hasExclusive := state.ExclusiveTag(tag)
	var removeExclusive bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			removeExclusive = on && hasExclusive && r.HasTag(exclusive)
		}
	})
	meta := event.TagMetadata{Order: "0.5"}
	var err error
	if on {
		if removeExclusive {
			_ = s.client.Client.RemoveTag(ctx, roomID, exclusive)
		}
		err = s.client.Client.AddTagWithCustomData(ctx, roomID, tag, &meta)
	} else {
		err = s.client.Client.RemoveTag(ctx, roomID, tag)
	}
	if err != nil {
		return err
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.SetTag(tag, meta, on)
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// SetRoomMarkedUnread sets the room's m.marked_unread flag. Clearing it marks
// the room read up to the click with the same fixed-event flow as rail reads,
// waiting for the server writes before returning.
func (s *Service) SetRoomMarkedUnread(ctx context.Context, roomID id.RoomID, unread bool) error {
	if s == nil || s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}
	if !unread {
		return s.markRoomRead(ctx, roomID)
	}
	if err := s.client.Client.SetRoomAccountData(ctx, roomID, event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{
		Unread: unread,
	}); err != nil {
		return err
	}
	s.store.WithTrackedLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.SetMarkedUnread(true)
			st.MarkDirtyLocked(state.DomainRoomList)
		}
	})
	s.notify()
	return nil
}

// UserDetails holds profile, presence, room role, and DM info for a Matrix user.
type UserDetails struct {
	UserID      id.UserID
	RoomID      id.RoomID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	Presence    state.PresenceState
	InRoom      bool
	IsBanned    bool
	HasRoomRole bool
	PowerLevel  int
	IsCreator   bool
	IsMuted     bool
	ExistingDM  id.RoomID
	IsSelf      bool
	TimeZone    string
}

// RoomMembership returns userID's cached membership in roomID (e.g.
// event.MembershipJoin, event.MembershipBan, event.MembershipLeave), or ""
// when the user has no membership state in the room.
func (s *Service) RoomMembership(roomID id.RoomID, userID id.UserID) event.Membership {
	if s == nil || roomID == "" || userID == "" {
		return ""
	}
	if membership, known := s.roomState.Membership(roomID, userID); known {
		return membership
	}
	if s.store != nil {
		var joined bool
		s.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Members[roomID] {
				if m.UserID == userID {
					joined = true
					break
				}
			}
		})
		if joined {
			return event.MembershipJoin
		}
	}
	return ""
}

// GetUserDetails gathers known details for userID (optionally in roomID) from
// local state without blocking on network requests.
func (s *Service) GetUserDetails(ctx context.Context, userID id.UserID, roomID id.RoomID) *UserDetails {
	if userID == "" {
		return nil
	}
	d := &UserDetails{
		UserID:     userID,
		RoomID:     roomID,
		ColorIndex: state.ColorIndexFor(string(userID)),
	}

	s.store.WithRLock(func(st *state.Store) {
		d.IsSelf = st.Account.UserID == userID
		d.Presence = st.Presence[userID]
		if d.IsSelf {
			if st.Account.DisplayName != "" {
				d.DisplayName = st.Account.DisplayName
			}
			if st.Account.AvatarMXC != "" {
				d.AvatarMXC = st.Account.AvatarMXC
			}
			if _, ok := ParseTimeZone(st.Account.TimeZone); ok {
				d.TimeZone = st.Account.TimeZone
			}
		}
		// Check members in the active room first for display name, avatar, and role.
		if roomID != "" {
			for _, m := range st.Members[roomID] {
				if m.UserID == userID {
					if m.DisplayName != "" {
						d.DisplayName = m.DisplayName
					}
					if m.AvatarMXC != "" {
						d.AvatarMXC = m.AvatarMXC
					}
					d.PowerLevel = m.PowerLevel
					d.IsCreator = m.IsCreator
					d.IsMuted = m.IsMuted
					d.InRoom = true
					d.HasRoomRole = true
					break
				}
			}
			if d.DisplayName == "" {
				for i := len(st.Timelines[roomID]) - 1; i >= 0; i-- {
					msg := st.Timelines[roomID][i]
					if msg.Sender == userID {
						if msg.SenderName != "" {
							d.DisplayName = msg.SenderName
						}
						if msg.SenderAvatarMXC != "" {
							d.AvatarMXC = msg.SenderAvatarMXC
						}
						break
					}
				}
			}
		}
		// Look for an existing DM room.
		for _, r := range st.Rooms {
			if r.IsSpace || st.HiddenByUpgradeLocked(r) {
				continue
			}
			if r.IsDirect() && r.DMUserID == userID && d.ExistingDM == "" {
				d.ExistingDM = r.ID
			}
		}
		for rid, members := range st.Members {
			if r, ok := st.Rooms[rid]; ok && r.IsSpace {
				continue
			}
			for _, m := range members {
				if m.UserID == userID {
					if d.DisplayName == "" && m.DisplayName != "" {
						d.DisplayName = m.DisplayName
					}
					if d.AvatarMXC == "" && m.AvatarMXC != "" {
						d.AvatarMXC = m.AvatarMXC
					}
					break
				}
			}
		}
	})

	// Fallback to service member cache if needed.
	if d.DisplayName == "" || d.AvatarMXC == "" {
		if meta, ok := s.roomState.Member(roomID, userID); ok {
			if d.DisplayName == "" && meta.DisplayName != "" {
				d.DisplayName = meta.DisplayName
			}
			if d.AvatarMXC == "" && meta.AvatarMXC != "" {
				d.AvatarMXC = meta.AvatarMXC
			}
		}
	}

	if (d.DisplayName == "" || d.AvatarMXC == "") && roomID != "" && s.client != nil && s.client.DB != nil {
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(userID)); err == nil && evt != nil && len(evt.Content) > 0 {
			var mc event.MemberEventContent
			if json.Unmarshal(evt.Content, &mc) == nil {
				if d.DisplayName == "" && mc.Displayname != "" {
					d.DisplayName = mc.Displayname
				}
				if d.AvatarMXC == "" && mc.AvatarURL != "" {
					d.AvatarMXC = mc.AvatarURL
				}
			}
		}
	}

	if roomID != "" {
		membership := s.RoomMembership(roomID, userID)
		if !d.InRoom {
			d.InRoom = membership == event.MembershipJoin
		}
		d.IsBanned = membership == event.MembershipBan
		if d.InRoom {
			if pl := s.roomState.PowerLevels(ctx, roomID); pl != nil {
				d.PowerLevel = pl.GetUserLevel(userID)
				d.IsCreator = roomstate.IsCreator(pl, userID)
				d.IsMuted = roomstate.IsMuted(pl, s.isRoomEncrypted(ctx, roomID), userID)
				d.HasRoomRole = true
			}
		}
	}
	if tz, ok := s.cachedUserTimeZone(userID); ok {
		d.TimeZone = tz
	}
	if d.DisplayName == "" {
		d.DisplayName = string(userID)
	}
	d.Abbr = state.AbbrFor(d.DisplayName)
	return d
}

// newRoomSyncTimeout is how long to wait for sync to deliver a created room.
const newRoomSyncTimeout = 30 * time.Second

func (s *Service) findDM(userID id.UserID) (roomID id.RoomID) {
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if !r.IsSpace && r.IsDirect() && r.DMUserID == userID && !st.HiddenByUpgradeLocked(r) {
				roomID = r.ID
				break
			}
		}
	})
	return roomID
}

// VerifyUser asks userID in their direct chat to verify each other, creating
// the chat if there is none.
func (s *Service) VerifyUser(ctx context.Context, userID id.UserID) error {
	roomID := s.findDM(userID)
	if roomID == "" {
		var err error
		if roomID, err = s.OpenOrCreateDM(ctx, userID); err != nil {
			return err
		}
		// Before sync delivers the new room, the request would go out unencrypted.
		if err = s.waitEncryptedRoom(ctx, roomID); err != nil {
			return err
		}
	}
	return s.trust.StartUserVerification(ctx, roomID, userID)
}

// VerificationPeerName names the other user of v.
func (s *Service) VerificationPeerName(v state.Verification) string {
	return s.roomState.MemberName(v.RoomID, v.UserID)
}

func (s *Service) waitEncryptedRoom(ctx context.Context, roomID id.RoomID) error {
	ctx, cancel := context.WithTimeout(ctx, newRoomSyncTimeout)
	defer cancel()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		var ready bool
		s.store.WithRLock(func(st *state.Store) {
			r := st.Rooms[roomID]
			ready = r != nil && r.IsEncrypted
		})
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

// OpenOrCreateDM returns an existing direct chat with userID or creates a new
// encrypted direct message room and records it in m.direct account data.
func (s *Service) OpenOrCreateDM(ctx context.Context, userID id.UserID) (id.RoomID, error) {
	if userID == "" || s.client == nil || s.client.API == nil {
		return "", mxerr.ErrClientUnavailable
	}
	if existing := s.findDM(userID); existing != "" {
		return existing, nil
	}

	resp, err := s.client.API.CreateRoom(ctx, &mautrix.ReqCreateRoom{
		Preset:   "trusted_private_chat",
		IsDirect: true,
		Invite:   []id.UserID{userID},
		InitialState: s.withCallSlot([]*event.Event{
			{
				Type: event.StateEncryption,
				Content: event.Content{
					Parsed: &event.EncryptionEventContent{
						Algorithm: id.AlgorithmMegolmV1,
					},
				},
			},
		}, true),
	})
	if err != nil {
		return "", classifyInviteError(err)
	}
	return resp.RoomID, nil
}

// JoinRoom joins a room by ID or #alias:server, through the via servers when
// given.
func (s *Service) JoinRoom(ctx context.Context, roomIDOrAlias string, via []string) (id.RoomID, error) {
	resp, err := s.client.API.JoinRoom(ctx, &jsoncmd.JoinRoomParams{
		RoomIDOrAlias: strings.TrimSpace(roomIDOrAlias),
		Via:           via,
	})
	if err != nil {
		// Synapse uses M_FORBIDDEN for guest joins, including rooms that disallow guests.
		// compat(synapse)
		if s.IsGuest() && errors.Is(err, mautrix.MForbidden) {
			return "", errors.Join(ErrGuestAccessForbidden, err)
		}
		return "", classifyGuestError(err)
	}
	return resp.RoomID, nil
}

// upgradeVia returns the servers to join a replacement room through: the
// server of the m.room.tombstone sender. Room IDs from room version 12 on
// carry no server, so this is the only server known to be in the new room.
func upgradeVia(sender id.UserID) []string {
	if _, server, err := sender.Parse(); err == nil && server != "" {
		return []string{server}
	}
	return nil
}
