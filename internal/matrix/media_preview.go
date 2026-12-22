// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/msc"
	"crychic/internal/state"
)

const (
	mediaPreviewsKey = "media_previews"
	inviteAvatarsKey = "invite_avatars"
)

// parseMediaPreviewConfig reads one m.media_preview_config event. A property
// that is present with an unrecognised value parses as off, as Matrix v1.20
// requires, so later resolution only sees known values.
func parseMediaPreviewConfig(raw []byte) state.MediaPreviewConfig {
	var obj map[string]jsontext.Value
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return state.MediaPreviewConfig{}
	}
	return state.MediaPreviewConfig{
		MediaPreviews: parseMediaPreviewValue(obj, mediaPreviewsKey, true),
		InviteAvatars: parseMediaPreviewValue(obj, inviteAvatarsKey, false),
	}
}

func parseMediaPreviewValue(obj map[string]jsontext.Value, key string, allowPrivate bool) state.MediaPreviewValue {
	raw, ok := obj[key]
	if !ok {
		return state.MediaPreviewUnset
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return state.MediaPreviewOff
	}
	switch state.MediaPreviewValue(v) {
	case state.MediaPreviewOn:
		return state.MediaPreviewOn
	case state.MediaPreviewPrivate:
		if allowPrivate {
			return state.MediaPreviewPrivate
		}
	}
	return state.MediaPreviewOff
}

// resolveMediaPreviewValue picks the room value, then the global value, then on.
func resolveMediaPreviewValue(room, global state.MediaPreviewValue) state.MediaPreviewValue {
	if room != state.MediaPreviewUnset {
		return room
	}
	if global != state.MediaPreviewUnset {
		return global
	}
	return state.MediaPreviewOn
}

// isPrivateJoinRule reports whether a room counts as private for media
// previews. A room without a known join rule counts as public.
func isPrivateJoinRule(rule event.JoinRule) bool {
	switch rule {
	case event.JoinRuleInvite, event.JoinRuleKnock, event.JoinRuleRestricted, event.JoinRuleKnockRestricted:
		return true
	}
	return false
}

func mediaPreviewsAllowed(v state.MediaPreviewValue, rule event.JoinRule) bool {
	switch v {
	case state.MediaPreviewOn:
		return true
	case state.MediaPreviewPrivate:
		return isPrivateJoinRule(rule)
	}
	return false
}

// buildMediaPreviewConfig sets or, for the unset value, removes key while
// keeping every other field of the existing content.
func buildMediaPreviewConfig(existing []byte, key string, v state.MediaPreviewValue) map[string]jsontext.Value {
	content := make(map[string]jsontext.Value)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]jsontext.Value)
		}
	}
	if v == state.MediaPreviewUnset {
		delete(content, key)
	} else {
		raw, _ := json.Marshal(string(v))
		content[key] = raw
	}
	return content
}

func (s *Service) mediaPreviewData(ctx context.Context, roomID id.RoomID, typ event.Type) (*database.AccountData, error) {
	db := s.client.DB.AccountData
	if roomID == "" {
		return db.GetGlobal(ctx, s.client.Account.UserID, typ)
	}
	return db.GetRoom(ctx, s.client.Account.UserID, roomID, typ)
}

func (s *Service) storedMediaPreview(ctx context.Context, roomID id.RoomID, names []string) (*database.AccountData, error) {
	for _, name := range names {
		ad, err := s.mediaPreviewData(ctx, roomID, event.Type{Type: name, Class: event.AccountDataEventType})
		if err != nil || ad != nil {
			return ad, err
		}
	}
	return nil, nil
}

// Incremental sync can contain only the fallback even when the stable event
// exists. Check higher-priority forms before applying such a delta.
func (s *Service) syncedMediaPreview(roomID id.RoomID, data map[event.Type]*database.AccountData) (state.MediaPreviewConfig, bool) {
	if len(data) == 0 {
		return state.MediaPreviewConfig{}, false
	}
	names := msc.MediaPreviewConfig.Reads()
	for i, name := range names {
		ad, ok := data[event.Type{Type: name, Class: event.AccountDataEventType}]
		if !ok {
			continue
		}
		if i > 0 && s.client != nil && s.client.DB != nil && s.client.Account != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			prior, err := s.storedMediaPreview(ctx, roomID, names[:i])
			if err != nil {
				s.log.Debug().Err(err).Msg("Failed to read media preview config from local DB")
				return state.MediaPreviewConfig{}, false
			}
			if prior != nil {
				ad = prior
			}
		}
		if ad == nil {
			return state.MediaPreviewConfig{}, true
		}
		return parseMediaPreviewConfig(ad.Content), true
	}
	return state.MediaPreviewConfig{}, false
}

func (s *Service) loadMediaPreviewConfig(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	ad, err := s.storedMediaPreview(ctx, "", msc.MediaPreviewConfig.Reads())
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read media preview config from local DB")
		return
	}
	var cfg state.MediaPreviewConfig
	if ad != nil {
		cfg = parseMediaPreviewConfig(ad.Content)
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.MediaPreview = cfg
	})
}

func (s *Service) setRoomMediaPreviewLocked(roomID id.RoomID, cfg state.MediaPreviewConfig) {
	if s.roomMediaPreview == nil {
		s.roomMediaPreview = make(map[id.RoomID]state.MediaPreviewConfig)
	}
	s.roomMediaPreview[roomID] = cfg
}

// roomPreviewInputs returns the room-level config and the join rule of a
// joined room, reading the local database once for rooms sync has not
// reported yet.
func (s *Service) roomPreviewInputs(roomID id.RoomID) (state.MediaPreviewConfig, event.JoinRule) {
	s.mu.Lock()
	cfg, haveCfg := s.roomMediaPreview[roomID]
	rule, haveRule := s.joinRules[roomID]
	if !haveRule {
		rule, haveRule = s.roomJoinRules[roomID]
	}
	s.mu.Unlock()
	if haveCfg && haveRule {
		return cfg, rule
	}
	if s.client == nil || s.client.DB == nil || s.client.Account == nil {
		return cfg, rule
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !haveCfg {
		ad, err := s.storedMediaPreview(ctx, roomID, msc.MediaPreviewConfig.Reads())
		if err == nil {
			if ad != nil {
				cfg = parseMediaPreviewConfig(ad.Content)
			}
			s.mu.Lock()
			if _, ok := s.roomMediaPreview[roomID]; !ok {
				s.setRoomMediaPreviewLocked(roomID, cfg)
			}
			s.mu.Unlock()
		}
	}
	if !haveRule {
		evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
		if err == nil {
			if evt != nil {
				var c event.JoinRulesEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					rule = c.JoinRule
				}
			}
			s.mu.Lock()
			if _, ok := s.roomJoinRules[roomID]; !ok {
				if s.roomJoinRules == nil {
					s.roomJoinRules = make(map[id.RoomID]event.JoinRule)
				}
				s.roomJoinRules[roomID] = rule
			}
			s.mu.Unlock()
		}
	}
	return cfg, rule
}

func (s *Service) globalMediaPreview() state.MediaPreviewConfig {
	var cfg state.MediaPreviewConfig
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) { cfg = st.Account.MediaPreview })
	}
	return cfg
}

// ShouldShowMediaPreview reports whether media in a joined room may render
// and download without the user asking for it.
func (s *Service) ShouldShowMediaPreview(roomID id.RoomID) bool {
	room, rule := s.roomPreviewInputs(roomID)
	v := resolveMediaPreviewValue(room.MediaPreviews, s.globalMediaPreview().MediaPreviews)
	return mediaPreviewsAllowed(v, rule)
}

// ShouldShowInviteAvatars reports whether avatars of pending invites may
// render. Invited rooms have no room account data, so only the global
// config applies.
func (s *Service) ShouldShowInviteAvatars() bool {
	return resolveMediaPreviewValue(state.MediaPreviewUnset, s.globalMediaPreview().InviteAvatars) == state.MediaPreviewOn
}

// ShouldShowMedia reports whether one media event may render: either the
// user revealed it or the resolved config allows it.
func (s *Service) ShouldShowMedia(roomID id.RoomID, eventID id.EventID) bool {
	if eventID != "" {
		s.mu.Lock()
		_, revealed := s.revealedMedia[eventID]
		s.mu.Unlock()
		if revealed {
			return true
		}
	}
	return s.ShouldShowMediaPreview(roomID)
}

// RoomMediaPreview returns the room-level config as stored, unset fields included.
func (s *Service) RoomMediaPreview(roomID id.RoomID) state.MediaPreviewConfig {
	cfg, _ := s.roomPreviewInputs(roomID)
	return cfg
}

// RevealMedia shows one hidden media event and remembers the choice.
func (s *Service) RevealMedia(roomID id.RoomID, eventID id.EventID) {
	if eventID == "" {
		return
	}
	s.mu.Lock()
	if s.revealedMedia == nil {
		s.revealedMedia = make(map[id.EventID]struct{})
	}
	s.revealedMedia[eventID] = struct{}{}
	db := s.sqlDB
	s.mu.Unlock()
	s.notify()
	if db == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := saveRevealedMediaDB(ctx, db, roomID, eventID); err != nil {
			s.log.Warn().Err(err).Msg("Failed to save revealed media")
		}
	}()
}

// SetMediaPreviews writes media_previews to the global config.
func (s *Service) SetMediaPreviews(ctx context.Context, v state.MediaPreviewValue) error {
	return s.setMediaPreview(ctx, "", mediaPreviewsKey, v)
}

// SetInviteAvatars writes invite_avatars to the global config.
func (s *Service) SetInviteAvatars(ctx context.Context, v state.MediaPreviewValue) error {
	return s.setMediaPreview(ctx, "", inviteAvatarsKey, v)
}

// SetRoomMediaPreviews writes media_previews to the room-level config of
// roomID. The unset value removes the override so the global value applies.
func (s *Service) SetRoomMediaPreviews(ctx context.Context, roomID id.RoomID, v state.MediaPreviewValue) error {
	return s.setMediaPreview(ctx, roomID, mediaPreviewsKey, v)
}

func (s *Service) setMediaPreview(ctx context.Context, roomID id.RoomID, key string, v state.MediaPreviewValue) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	s.mediaPreviewMu.Lock()
	defer s.mediaPreviewMu.Unlock()
	cli := s.client.Client
	var existing jsontext.Value
	for _, name := range msc.MediaPreviewConfig.Reads() {
		var err error
		if roomID == "" {
			err = cli.GetAccountData(ctx, name, &existing)
		} else {
			err = cli.GetRoomAccountData(ctx, roomID, name, &existing)
		}
		if errors.Is(err, mautrix.MNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		break
	}
	updated := buildMediaPreviewConfig(existing, key, v)
	for _, name := range msc.MediaPreviewConfig.Writes() {
		var err error
		if roomID == "" {
			err = cli.SetAccountData(ctx, name, updated)
		} else {
			err = cli.SetRoomAccountData(ctx, roomID, name, updated)
		}
		if err != nil {
			return err
		}
	}
	raw, _ := json.Marshal(updated)
	cfg := parseMediaPreviewConfig(raw)
	if roomID != "" {
		s.mu.Lock()
		s.setRoomMediaPreviewLocked(roomID, cfg)
		s.mu.Unlock()
	} else if s.store != nil {
		s.store.WithLock(func(st *state.Store) { st.Account.MediaPreview = cfg })
	}
	s.notify()
	return nil
}

func saveRevealedMediaDB(ctx context.Context, db *sql.DB, roomID id.RoomID, eventID id.EventID) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO crychic_revealed_media (event_id, room_id, revealed_at) VALUES (?, ?, ?)
		 ON CONFLICT(event_id) DO NOTHING`,
		string(eventID), string(roomID), time.Now().UnixMilli(),
	)
	return err
}

func loadRevealedMediaDB(ctx context.Context, db *sql.DB) (map[id.EventID]struct{}, error) {
	out := make(map[id.EventID]struct{})
	if db == nil {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT event_id FROM crychic_revealed_media`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var evID string
		if err := rows.Scan(&evID); err != nil {
			return nil, err
		}
		out[id.EventID(evID)] = struct{}{}
	}
	return out, rows.Err()
}

func (s *Service) loadRevealedMedia(ctx context.Context) {
	revealed, err := loadRevealedMediaDB(ctx, s.sqlDB)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load revealed media")
		return
	}
	s.mu.Lock()
	s.revealedMedia = revealed
	s.mu.Unlock()
}
