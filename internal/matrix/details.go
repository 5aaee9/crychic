// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"

	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"github.com/tidwall/gjson"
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
	s.mu.Lock()
	if rule, ok := s.joinRules[roomID]; ok && rule != "" {
		d.JoinRule = rule
	}
	if alias, ok := s.canonicalAliases[roomID]; ok {
		d.CanonicalAlias = alias.Alias
		d.AltAliases = slices.Clone(alias.AltAliases)
	}
	s.mu.Unlock()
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
		if pl := s.roomPowerLevels(ctx, roomID); pl != nil {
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
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.SetTag(tag, meta, on)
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
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.SetMarkedUnread(true)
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
	s.mu.Lock()
	metaMap := s.memberNames[roomID]
	if meta, ok := metaMap[userID]; ok {
		s.mu.Unlock()
		return event.Membership(meta.Membership)
	}
	hasMap := len(metaMap) > 0
	s.mu.Unlock()
	if hasMap {
		return ""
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
			if r.IsSpace {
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
		s.mu.Lock()
		if roomID != "" {
			if meta, ok := s.memberNames[roomID][userID]; ok {
				if d.DisplayName == "" && meta.DisplayName != "" {
					d.DisplayName = meta.DisplayName
				}
				if d.AvatarMXC == "" && meta.AvatarMXC != "" {
					d.AvatarMXC = meta.AvatarMXC
				}
			}
		}
		s.mu.Unlock()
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
			if pl := s.roomPowerLevels(ctx, roomID); pl != nil {
				d.PowerLevel = pl.GetUserLevel(userID)
				d.IsCreator = isRoomCreator(pl, userID)
				d.IsMuted = isPowerLevelMuted(pl, s.isRoomEncrypted(ctx, roomID), userID)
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

// OpenOrCreateDM returns an existing direct chat with userID or creates a new
// encrypted direct message room and records it in m.direct account data.
func (s *Service) OpenOrCreateDM(ctx context.Context, userID id.UserID) (id.RoomID, error) {
	if userID == "" || s.client == nil || s.client.API == nil {
		return "", mxerr.ErrClientUnavailable
	}
	var existing id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if !r.IsSpace && r.IsDirect() && r.DMUserID == userID {
				existing = r.ID
				break
			}
		}
	})
	if existing != "" {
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

// MessageLink is a matrix.to permalink to eventID, sent by sender in
// roomID, routed through servers that can lead to the room. It is empty for
// a local echo, which has no event ID yet.
func (s *Service) MessageLink(roomID id.RoomID, eventID id.EventID, sender id.UserID) string {
	if roomID == "" || eventID == "" || strings.HasPrefix(string(eventID), "~") {
		return ""
	}
	return messageLink(roomID, eventID, roomVia(s.selfUserID(), sender, s.roomMembersSnapshot(roomID)))
}

func messageLink(roomID id.RoomID, eventID id.EventID, via []string) string {
	return roomID.EventURI(eventID, via...).MatrixToURL()
}

// MessageSource holds inspectable metadata and pretty-printed event JSON for
// the Message Properties / View Source dialog.
type MessageSource struct {
	EventID        id.EventID
	RoomID         id.RoomID
	Sender         id.UserID
	SenderName     string
	KeySharedBy    id.UserID
	PrevSender     id.UserID
	PrevSenderName string
	EventType      string
	Timestamp      time.Time
	Encrypted      bool
	SessionID      id.SessionID
	DecryptedJSON  string
	OriginalJSON   string
	MatrixToLink   string
}

func decodeJSONForDisplay(raw []byte) any {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}

func marshalPrettyJSON(v any) string {
	var buf bytes.Buffer
	if err := json.MarshalWrite(&buf, v, jsontext.WithIndent("  "), json.Deterministic(true)); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

// GetMessageSource loads event metadata and pretty-printed JSON source for
// roomID/eventID from the local cache or database.
func (s *Service) GetMessageSource(ctx context.Context, roomID id.RoomID, eventID id.EventID) *MessageSource {
	if s == nil || roomID == "" || eventID == "" {
		return nil
	}
	s.mu.Lock()
	ev := s.eventCache.GetByID(eventID)
	s.mu.Unlock()
	if ev == nil && s.client != nil && s.client.DB != nil {
		ev, _ = s.client.DB.Event.GetByID(ctx, roomID, eventID)
	}
	if ev == nil || (ev.StateKey == nil && s.isIgnoredSender(ev.Sender)) {
		return nil
	}

	redacted := ev.RedactedBy != ""
	evType := ev.Type
	if !redacted && ev.DecryptedType != "" {
		evType = ev.DecryptedType
	}
	sessionID := ev.MegolmSessionID
	if redacted {
		sessionID = ""
	}
	src := &MessageSource{
		EventID:      ev.ID,
		RoomID:       ev.RoomID,
		Sender:       ev.Sender,
		SenderName:   s.resolveMemberName(ev.RoomID, ev.Sender),
		EventType:    evType,
		Timestamp:    ev.Timestamp.Time,
		Encrypted:    ev.Type == event.EventEncrypted.Type,
		SessionID:    sessionID,
		MatrixToLink: s.MessageLink(ev.RoomID, ev.ID, ev.Sender),
	}

	// Build a clean full event envelope for OriginalJSON and (if encrypted) DecryptedJSON.
	origEnv := map[string]any{
		"event_id":         ev.ID,
		"room_id":          ev.RoomID,
		"sender":           ev.Sender,
		"type":             ev.Type,
		"origin_server_ts": ev.Timestamp.UnixMilli(),
	}
	if ev.StateKey != nil {
		origEnv["state_key"] = *ev.StateKey
		if !redacted {
			src.PrevSender = id.UserID(gjson.GetBytes(ev.Unsigned, "prev_sender").Str)
			if src.PrevSender != "" {
				src.PrevSenderName = s.resolveMemberName(ev.RoomID, src.PrevSender)
			}
		}
	}
	if redacted {
		// Matrix redaction strips non-protected keys, stickiness, and any
		// decrypted payload, keeping only protected content keys and
		// unsigned.redacted_because.
		origEnv["content"] = redactedContentForDisplay(ev.Type, ev.Content)
		if unsigned := s.redactedUnsignedEnvelope(ev); unsigned != nil {
			origEnv["unsigned"] = unsigned
		}
	} else {
		content := ev.Content
		if !src.Encrypted {
			content = s.editedContentForDisplay(ev, evType, content)
		}
		origEnv["content"] = decodeJSONForDisplay(content)
		sticky := stickyEnvelope(ev.StickyDuration.Duration)
		if sticky != nil {
			origEnv[msc.StickyObject.Unstable] = sticky
		}
		if len(ev.Unsigned) > 2 {
			origEnv["unsigned"] = decodeJSONForDisplay(ev.Unsigned)
		}
	}
	src.OriginalJSON = marshalPrettyJSON(origEnv)

	if !redacted && len(ev.Decrypted) > 0 {
		decEnv := map[string]any{
			"event_id":         ev.ID,
			"room_id":          ev.RoomID,
			"sender":           ev.Sender,
			"type":             evType,
			"origin_server_ts": ev.Timestamp.UnixMilli(),
			"content":          decodeJSONForDisplay(s.editedContentForDisplay(ev, evType, ev.Decrypted)),
		}
		// The sticky object sits outside the encrypted payload, so it is
		// part of the event either way.
		if sticky := stickyEnvelope(ev.StickyDuration.Duration); sticky != nil {
			decEnv[msc.StickyObject.Unstable] = sticky
		}
		src.DecryptedJSON = marshalPrettyJSON(decEnv)
	}

	return src
}

// editedContentForDisplay is content with the latest edit's m.new_content
// applied, as the timeline shows it, or content when there is no usable edit.
func (s *Service) editedContentForDisplay(ev *database.Event, evType string, content jsontext.Value) jsontext.Value {
	if ev.LastEditRowID == 0 || (evType != event.EventMessage.Type && evType != event.EventSticker.Type) {
		return content
	}
	edit := s.lastEditOf(ev)
	if edit == nil || edit.RedactedBy != "" {
		return content
	}
	editRaw := edit.Content
	if len(edit.Decrypted) > 0 {
		editRaw = edit.Decrypted
	}
	var e struct {
		NewContent jsontext.Value `json:"m.new_content"`
	}
	var orig map[string]jsontext.Value
	if json.Unmarshal(editRaw, &e) != nil || len(e.NewContent) == 0 || json.Unmarshal(content, &orig) != nil {
		return content
	}
	edited, err := applyEdit(orig, e.NewContent)
	if err != nil {
		return content
	}
	out, err := marshalVerbatim(edited)
	if err != nil {
		return content
	}
	return out
}

var redactedContentAllowedKeys = map[string][]string{
	event.StateMember.Type:            {"membership", "join_authorised_via_users_server"},
	event.StateJoinRules.Type:         {"join_rule", "allow"},
	event.StatePowerLevels.Type:       {"ban", "events", "events_default", "invite", "kick", "redact", "state_default", "users", "users_default"},
	event.StateHistoryVisibility.Type: {"history_visibility"},
	event.EventRedaction.Type:         {"redacts"},
}

func redactedContentForDisplay(evtType string, raw []byte) any {
	if evtType == event.StateCreate.Type {
		if v := decodeJSONForDisplay(raw); v != nil {
			return v
		}
		return map[string]any{}
	}
	allowed, ok := redactedContentAllowedKeys[evtType]
	if !ok {
		return map[string]any{}
	}
	var src map[string]any
	if err := json.Unmarshal(raw, &src); err != nil || len(src) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any)
	for _, k := range allowed {
		if v, exists := src[k]; exists {
			out[k] = v
		}
	}
	if evtType == event.StateMember.Type {
		if tpi, ok := src["third_party_invite"].(map[string]any); ok {
			if signed, exists := tpi["signed"]; exists {
				out["third_party_invite"] = map[string]any{"signed": signed}
			}
		}
	}
	return out
}

func (s *Service) redactedUnsignedEnvelope(ev *database.Event) map[string]any {
	if len(ev.Unsigned) > 2 {
		var unsigned map[string]jsontext.Value
		if err := json.Unmarshal(ev.Unsigned, &unsigned); err == nil {
			if rb := bytes.TrimSpace(unsigned["redacted_because"]); len(rb) > 0 && string(rb) != "null" {
				return map[string]any{"redacted_because": decodeJSONForDisplay(rb)}
			}
		}
	}
	if redEv := s.redactionOf(ev); redEv != nil {
		return map[string]any{
			"redacted_because": map[string]any{
				"event_id":         redEv.ID,
				"room_id":          redEv.RoomID,
				"sender":           redEv.Sender,
				"type":             redEv.Type,
				"origin_server_ts": redEv.Timestamp.UnixMilli(),
				"content":          decodeJSONForDisplay(redEv.Content),
			},
		}
	}
	return nil
}

func (s *Service) markCachedEventRedacted(eventID, redactionID id.EventID) {
	if s == nil || s.eventCache == nil || eventID == "" || redactionID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ev := s.eventCache.GetByID(eventID)
	if ev == nil || ev.RedactedBy != "" {
		return
	}
	cp := *ev
	cp.RedactedBy = redactionID
	s.eventCache.Put(cp.RowID, &cp)
}

// stickyEnvelope rebuilds an event's sticky object from its sticky duration
// as the local database keeps it, capped at one hour, or returns nil for an
// event that was not sent sticky.
func stickyEnvelope(duration time.Duration) map[string]any {
	if duration <= 0 {
		return nil
	}
	return map[string]any{"duration_ms": duration.Milliseconds()}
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
