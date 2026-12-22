// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

var (
	ErrCannotModifyCreator = errors.New("cannot modify room creator power level")
	ErrInvalidUserID       = errors.New("invalid Matrix user ID")
)

// RoomPowerLevelsSnapshot is a read-only view of a room's effective power levels.
type RoomPowerLevelsSnapshot struct {
	UsersDefault     int
	EventsDefault    int
	StateDefault     int
	Invite           int
	Kick             int
	Ban              int
	Redact           int
	NotifyRoom       int
	Events           map[string]int
	Users            map[id.UserID]int
	Creators         []id.UserID
	IsEncrypted      bool
	SendThreshold    int
	OwnUserID        id.UserID
	OwnPowerLevel    int
	OwnIsCreator     bool
	CanEdit          bool
	PowerLevelsLevel int
}

// IsCreator reports whether userID is a room v12+ privileged creator.
func (s RoomPowerLevelsSnapshot) IsCreator(userID id.UserID) bool {
	return slices.Contains(s.Creators, userID)
}

// EffectiveUserLevel returns userID's effective power level under this snapshot.
func (s RoomPowerLevelsSnapshot) EffectiveUserLevel(userID id.UserID) int {
	if level, ok := s.Users[userID]; ok {
		return level
	}
	return s.UsersDefault
}

// IsMuted reports whether userID is currently below the room's message send threshold.
func (s RoomPowerLevelsSnapshot) IsMuted(userID id.UserID) bool {
	if s.IsCreator(userID) {
		return false
	}
	return s.EffectiveUserLevel(userID) < s.SendThreshold
}

// RoomPowerLevelsPatch describes desired room power level values to commit.
type RoomPowerLevelsPatch struct {
	UsersDefault  int
	EventsDefault int
	StateDefault  int
	Invite        int
	Kick          int
	Ban           int
	Redact        int
	NotifyRoom    int
	Events        map[string]int
	Users         map[id.UserID]int
}

func roomCreators(createEvt *event.Event) []id.UserID {
	if createEvt == nil {
		return nil
	}
	create := createEvt.Content.AsCreate()
	if create == nil || !create.SupportsCreatorPower() {
		return nil
	}
	creators := make([]id.UserID, 0, 1+len(create.AdditionalCreators))
	if createEvt.Sender != "" {
		creators = append(creators, createEvt.Sender)
	}
	for _, uid := range create.AdditionalCreators {
		if uid != "" && !slices.Contains(creators, uid) {
			creators = append(creators, uid)
		}
	}
	slices.Sort(creators)
	return creators
}

func isRoomCreator(pl *event.PowerLevelsEventContent, uid id.UserID) bool {
	return pl != nil && uid != "" && slices.Contains(roomCreators(pl.CreateEvent), uid)
}

func sendMessagePowerLevel(pl *event.PowerLevelsEventContent, encrypted bool) int {
	if pl == nil {
		return 0
	}
	msg := pl.GetEventLevel(event.EventMessage)
	if !encrypted {
		return msg
	}
	return max(msg, pl.GetEventLevel(event.EventEncrypted))
}

func muteTargetPowerLevel(pl *event.PowerLevelsEventContent, encrypted bool) int {
	if pl == nil {
		return -1
	}
	base := pl.GetEventLevel(event.EventMessage)
	if encrypted {
		base = min(base, pl.GetEventLevel(event.EventEncrypted))
	}
	return base - 1
}

func isPowerLevelMuted(pl *event.PowerLevelsEventContent, encrypted bool, uid id.UserID) bool {
	if pl == nil || uid == "" || isRoomCreator(pl, uid) {
		return false
	}
	return pl.GetUserLevel(uid) < sendMessagePowerLevel(pl, encrypted)
}

func validMatrixUserID(uid id.UserID) bool {
	s := string(uid)
	colon := strings.IndexByte(s, ':')
	return strings.HasPrefix(s, "@") && colon > 1 && colon < len(s)-1 && !strings.ContainsAny(s, " \t\r\n")
}

func (s *Service) isRoomEncrypted(ctx context.Context, roomID id.RoomID) bool {
	if roomID == "" {
		return false
	}
	if s.store != nil {
		var enc bool
		s.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[roomID]; r != nil {
				enc = r.IsEncrypted
			}
		})
		if enc {
			return true
		}
	}
	if s.client != nil && s.client.DB != nil {
		if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil && dbRoom.EncryptionEvent != nil && dbRoom.EncryptionEvent.Algorithm != "" {
			return true
		}
	}
	return false
}

// SendMessagePowerLevel returns the effective power level needed to send messages in roomID.
func (s *Service) SendMessagePowerLevel(ctx context.Context, roomID id.RoomID) int {
	if roomID == "" {
		return 0
	}
	return sendMessagePowerLevel(s.roomPowerLevels(ctx, roomID), s.isRoomEncrypted(ctx, roomID))
}

// IsMemberMuted reports whether userID is currently below the send-message threshold in roomID.
func (s *Service) IsMemberMuted(ctx context.Context, roomID id.RoomID, userID id.UserID) bool {
	if roomID == "" || userID == "" {
		return false
	}
	return isPowerLevelMuted(s.roomPowerLevels(ctx, roomID), s.isRoomEncrypted(ctx, roomID), userID)
}

// IsRoomCreator reports whether userID is a room v12+ privileged creator in roomID.
func (s *Service) IsRoomCreator(ctx context.Context, roomID id.RoomID, userID id.UserID) bool {
	if roomID == "" || userID == "" {
		return false
	}
	return isRoomCreator(s.roomPowerLevels(ctx, roomID), userID)
}

// GetRoomPowerLevels returns a snapshot of the room's current power levels and permissions.
func (s *Service) GetRoomPowerLevels(ctx context.Context, roomID id.RoomID) RoomPowerLevelsSnapshot {
	snap := RoomPowerLevelsSnapshot{
		StateDefault:     50,
		Kick:             50,
		Ban:              50,
		Redact:           50,
		NotifyRoom:       50,
		PowerLevelsLevel: 50,
		Events:           map[string]int{},
		Users:            map[id.UserID]int{},
	}
	if roomID == "" {
		return snap
	}
	snap.IsEncrypted = s.isRoomEncrypted(ctx, roomID)
	snap.OwnUserID = s.selfUserID()
	pl := s.roomPowerLevels(ctx, roomID)
	if pl == nil {
		return snap
	}
	snap.UsersDefault = pl.UsersDefault
	snap.EventsDefault = pl.EventsDefault
	snap.StateDefault = pl.StateDefault()
	snap.Invite = pl.Invite()
	snap.Kick = pl.Kick()
	snap.Ban = pl.Ban()
	snap.Redact = pl.Redact()
	snap.NotifyRoom = pl.Notifications.Room()
	snap.Creators = roomCreators(pl.CreateEvent)
	snap.SendThreshold = sendMessagePowerLevel(pl, snap.IsEncrypted)
	snap.PowerLevelsLevel = pl.GetEventLevel(event.StatePowerLevels)
	if len(pl.Events) > 0 {
		snap.Events = maps.Clone(pl.Events)
	}
	for uid, lvl := range pl.Users {
		if !slices.Contains(snap.Creators, uid) {
			snap.Users[uid] = lvl
		}
	}
	if snap.OwnUserID != "" {
		snap.OwnIsCreator = slices.Contains(snap.Creators, snap.OwnUserID)
		snap.OwnPowerLevel = pl.GetUserLevel(snap.OwnUserID)
		snap.CanEdit = snap.OwnIsCreator || snap.OwnPowerLevel >= snap.PowerLevelsLevel
	}
	return snap
}

func (s *Service) mutatePowerLevels(
	ctx context.Context,
	roomID id.RoomID,
	mutate func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error),
) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return mxerr.ErrClientUnavailable
	}

	s.plMutMu.Lock()
	defer s.plMutMu.Unlock()

	var raw map[string]jsontext.Value
	if err := s.client.Client.StateEvent(ctx, roomID, event.StatePowerLevels, "", &raw); err != nil {
		if errors.Is(err, mautrix.MNotFound) {
			raw = map[string]jsontext.Value{}
		} else {
			return fmt.Errorf("fetch power levels: %w", err)
		}
	}
	if raw == nil {
		raw = map[string]jsontext.Value{}
	}

	rawBytes, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	var cur event.PowerLevelsEventContent
	if err := json.Unmarshal(rawBytes, &cur); err != nil {
		return err
	}
	createEvt := s.roomCreateEvent(ctx, roomID)
	cur.CreateEvent = createEvt

	changed, err := mutate(&cur, raw)
	if err != nil || !changed {
		return err
	}

	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StatePowerLevels, "", raw); err != nil {
		return err
	}

	updatedBytes, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var updated event.PowerLevelsEventContent
	if err := json.Unmarshal(updatedBytes, &updated); err != nil {
		return nil
	}
	updated.CreateEvent = createEvt
	s.applyPowerLevelsOptimistic(ctx, roomID, &updated)
	return nil
}

func (s *Service) applyPowerLevelsOptimistic(ctx context.Context, roomID id.RoomID, updated *event.PowerLevelsEventContent) {
	encrypted := s.isRoomEncrypted(ctx, roomID)
	plCopy := updated.Clone()

	s.mu.Lock()
	if s.powerLevels == nil {
		s.powerLevels = make(map[id.RoomID]*event.PowerLevelsEventContent)
	}
	s.powerLevels[roomID] = plCopy
	rebuilt := s.buildMembersWithEncryptionLocked(roomID, encrypted)
	hasMeta := len(s.memberNames[roomID]) > 0
	s.mu.Unlock()

	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			if hasMeta {
				st.Members[roomID] = rebuilt
			}
			st.MembersRev[roomID]++
		})
	}
	s.notify()
}

func marshalRawInt(v int) jsontext.Value {
	b, _ := json.Marshal(v)
	return b
}

func applyUserLevelMutation(
	cur *event.PowerLevelsEventContent,
	raw map[string]jsontext.Value,
	target id.UserID,
	newLevel int,
	removeExplicit bool,
) (bool, error) {
	if !validMatrixUserID(target) {
		return false, ErrInvalidUserID
	}
	if isRoomCreator(cur, target) {
		return false, ErrCannotModifyCreator
	}

	_, hasExplicit := cur.Users[target]
	wantDelete := removeExplicit || newLevel == cur.UsersDefault
	if wantDelete && !hasExplicit {
		return false, nil
	}
	if !wantDelete && hasExplicit && cur.Users[target] == newLevel {
		return false, nil
	}

	users := map[id.UserID]int{}
	if existing, ok := raw["users"]; ok && len(existing) > 0 && string(existing) != "null" {
		if err := json.Unmarshal(existing, &users); err != nil {
			return false, err
		}
	}
	for _, creator := range roomCreators(cur.CreateEvent) {
		delete(users, creator)
	}
	if wantDelete {
		delete(users, target)
	} else {
		users[target] = newLevel
	}
	b, err := json.Marshal(users)
	if err != nil {
		return false, err
	}
	raw["users"] = b
	return true, nil
}

// SetMemberPowerLevel updates userID's power level in roomID's m.room.power_levels state event.
func (s *Service) SetMemberPowerLevel(ctx context.Context, roomID id.RoomID, userID id.UserID, level int) error {
	return s.mutatePowerLevels(ctx, roomID, func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error) {
		return applyUserLevelMutation(cur, raw, userID, level, false)
	})
}

// ResetMemberPowerLevel removes any explicit power-level override for userID.
func (s *Service) ResetMemberPowerLevel(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	return s.mutatePowerLevels(ctx, roomID, func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error) {
		return applyUserLevelMutation(cur, raw, userID, cur.UsersDefault, true)
	})
}

// MuteMember drops userID's power level below the room's message send threshold.
func (s *Service) MuteMember(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	encrypted := s.isRoomEncrypted(ctx, roomID)
	return s.mutatePowerLevels(ctx, roomID, func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error) {
		return applyUserLevelMutation(cur, raw, userID, muteTargetPowerLevel(cur, encrypted), false)
	})
}

// UnmuteMember restores userID's ability to send messages in roomID.
// When users_default already meets the send threshold, the explicit override is removed.
// Otherwise userID is explicitly set to the room's send threshold.
func (s *Service) UnmuteMember(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	encrypted := s.isRoomEncrypted(ctx, roomID)
	return s.mutatePowerLevels(ctx, roomID, func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error) {
		threshold := sendMessagePowerLevel(cur, encrypted)
		if cur.UsersDefault >= threshold {
			return applyUserLevelMutation(cur, raw, userID, cur.UsersDefault, true)
		}
		return applyUserLevelMutation(cur, raw, userID, threshold, false)
	})
}

// UpdateRoomPowerLevels atomically applies a room-wide power level patch.
func (s *Service) UpdateRoomPowerLevels(ctx context.Context, roomID id.RoomID, patch RoomPowerLevelsPatch) error {
	return s.mutatePowerLevels(ctx, roomID, func(cur *event.PowerLevelsEventContent, raw map[string]jsontext.Value) (bool, error) {
		creators := roomCreators(cur.CreateEvent)
		nextUsers := make(map[id.UserID]int, len(patch.Users))
		for uid, lvl := range patch.Users {
			trimmed := id.UserID(strings.TrimSpace(string(uid)))
			if !validMatrixUserID(trimmed) {
				return false, ErrInvalidUserID
			}
			if slices.Contains(creators, trimmed) {
				return false, ErrCannotModifyCreator
			}
			// Preserve untouched entries as-is; omit newly default-equivalent entries.
			if old, existed := cur.Users[trimmed]; !existed || old != lvl {
				if lvl == patch.UsersDefault {
					continue
				}
			}
			nextUsers[trimmed] = lvl
		}

		nextEvents := make(map[string]int, len(patch.Events))
		for rawType, lvl := range patch.Events {
			if evType := strings.TrimSpace(rawType); evType != "" {
				nextEvents[evType] = lvl
			}
		}

		changed := false
		setScalar := func(key string, oldVal, newVal int) {
			if oldVal != newVal {
				raw[key] = marshalRawInt(newVal)
				changed = true
			}
		}
		setScalar("users_default", cur.UsersDefault, patch.UsersDefault)
		setScalar("events_default", cur.EventsDefault, patch.EventsDefault)
		setScalar("state_default", cur.StateDefault(), patch.StateDefault)
		setScalar("invite", cur.Invite(), patch.Invite)
		setScalar("kick", cur.Kick(), patch.Kick)
		setScalar("ban", cur.Ban(), patch.Ban)
		setScalar("redact", cur.Redact(), patch.Redact)

		if cur.Notifications.Room() != patch.NotifyRoom {
			notifs := map[string]jsontext.Value{}
			if existing, ok := raw["notifications"]; ok && len(existing) > 0 && string(existing) != "null" {
				if err := json.Unmarshal(existing, &notifs); err != nil {
					return false, err
				}
			}
			notifs["room"] = marshalRawInt(patch.NotifyRoom)
			b, err := json.Marshal(notifs)
			if err != nil {
				return false, err
			}
			raw["notifications"] = b
			changed = true
		}

		if !maps.Equal(cur.Events, nextEvents) {
			b, err := json.Marshal(nextEvents)
			if err != nil {
				return false, err
			}
			raw["events"] = b
			changed = true
		}

		curUsersClean := make(map[id.UserID]int, len(cur.Users))
		for uid, lvl := range cur.Users {
			if !slices.Contains(creators, uid) {
				curUsersClean[uid] = lvl
			}
		}
		if !maps.Equal(curUsersClean, nextUsers) {
			b, err := json.Marshal(nextUsers)
			if err != nil {
				return false, err
			}
			raw["users"] = b
			changed = true
		}

		return changed, nil
	})
}
