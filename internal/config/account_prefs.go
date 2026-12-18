// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const accountPrefsFile = "preferences.json"

var saveAccountPrefsMu sync.Mutex

// DirectCallPolicy chooses which rooms may use peer-to-peer call media.
// The zero value allows peer-to-peer calls only in direct chats.
type DirectCallPolicy string

const (
	DirectCallDirectChats DirectCallPolicy = ""
	DirectCallOff         DirectCallPolicy = "off"
	DirectCallAllRooms    DirectCallPolicy = "all"
)

// IgnoredMessageMode controls how messages from ignored users appear in timelines.
// The zero value hides them completely.
type IgnoredMessageMode string

const (
	IgnoredMessagesHide        IgnoredMessageMode = ""
	IgnoredMessagesPlaceholder IgnoredMessageMode = "placeholder"
	IgnoredMessagesWithSender  IgnoredMessageMode = "sender"
)

func (m IgnoredMessageMode) ShowsPlaceholder() bool {
	return m == IgnoredMessagesPlaceholder || m == IgnoredMessagesWithSender
}

func (m IgnoredMessageMode) ShowsSender() bool {
	return m == IgnoredMessagesWithSender
}

// DirectCallPrefs controls when calls may connect peer-to-peer and whether
// peer-to-peer connections must be relayed through the homeserver's TURN server.
type DirectCallPrefs struct {
	Policy         DirectCallPolicy `json:"policy,omitempty"`
	PreferDirect   bool             `json:"prefer_direct,omitzero"`
	AllowAlongside bool             `json:"allow_alongside,omitzero"`
	RelayOnly      bool             `json:"relay_only,omitzero"`
}

// AllowsRoom reports whether peer-to-peer calls are allowed in a room.
func (p DirectCallPrefs) AllowsRoom(isDM bool) bool {
	switch p.Policy {
	case DirectCallOff:
		return false
	case DirectCallAllRooms:
		return true
	default:
		return isDM
	}
}

// SpaceSectionPrefs holds the sidebar group collapse/expand state for one space.
type SpaceSectionPrefs struct {
	RoomsCollapsed       bool     `json:"rooms_collapsed,omitzero"`
	LowPriorityCollapsed bool     `json:"low_priority_collapsed,omitzero"`
	LeftRoomsExpanded    bool     `json:"left_rooms_expanded,omitzero"`
	NotJoinedExpanded    bool     `json:"not_joined_expanded,omitzero"`
	CollapsedSubSpaces   []string `json:"collapsed_sub_spaces,omitempty"`
	CollapsedTags        []string `json:"collapsed_tags,omitempty"`
}

func (s SpaceSectionPrefs) IsZero() bool {
	return !s.RoomsCollapsed && !s.LowPriorityCollapsed && !s.LeftRoomsExpanded &&
		!s.NotJoinedExpanded && len(s.CollapsedSubSpaces) == 0 && len(s.CollapsedTags) == 0
}

func (s SpaceSectionPrefs) Clone() SpaceSectionPrefs {
	s.CollapsedSubSpaces = slices.Clone(s.CollapsedSubSpaces)
	s.CollapsedTags = slices.Clone(s.CollapsedTags)
	return s
}

type AccountPreferences struct {
	LastSpace                    string                          `json:"last_space,omitempty"`
	HomeHideSpaceRooms           bool                            `json:"home_hide_space_rooms,omitzero"`
	RoomSort                     RoomSort                        `json:"room_sort,omitempty"`
	RoomFilter                   RoomFilter                      `json:"room_filter,omitzero"`
	RoomFilterOrder              []string                        `json:"room_filter_order,omitempty"`
	SpaceSections                map[string]SpaceSectionPrefs    `json:"space_sections,omitempty"`
	LastStickerPack              string                          `json:"last_sticker_pack,omitempty"`
	LastInlinePack               string                          `json:"last_inline_pack,omitempty"`
	HiddenStickerPacks           []HiddenStickerPack             `json:"hidden_sticker_packs,omitempty"`
	RecentStickers               []RecentCustomItem              `json:"recent_stickers,omitempty"`
	RecentInlineEmoji            []RecentCustomItem              `json:"recent_inline_emoji,omitempty"`
	RecentReactions              []string                        `json:"recent_reactions,omitempty"`
	DirectoryServers             []string                        `json:"directory_servers,omitempty"`
	LastDirectoryServer          string                          `json:"last_directory_server,omitempty"`
	Notifications                NotificationPrefs               `json:"notifications"`
	TranslationRooms             map[string]RoomTranslationPrefs `json:"translation_rooms,omitempty"`
	PresenceMode                 PresenceMode                    `json:"presence_mode,omitempty"`
	AutoAwayMinutes              int                             `json:"auto_away_minutes"`
	PrivateReadReceipts          bool                            `json:"private_read_receipts,omitzero"`
	IgnoredMessages              IgnoredMessageMode              `json:"ignored_messages,omitempty"`
	DisableTypingNotifications   bool                            `json:"disable_typing_notifications,omitzero"`
	DisableURLPreviews           bool                            `json:"disable_url_previews,omitzero"`
	URLPreviewsInEncrypted       bool                            `json:"url_previews_in_encrypted,omitzero"`
	NeverSendToUnverifiedDevices bool                            `json:"never_send_to_unverified_devices,omitzero"`
	DirectCalls                  DirectCallPrefs                 `json:"direct_calls,omitzero"`
}

func DefaultAccountPreferences() AccountPreferences {
	return AccountPreferences{Notifications: NotificationPrefs{Enabled: true, ShowContent: true, Sound: true}, AutoAwayMinutes: 5, PresenceMode: PresenceAutomatic}
}

func (p AccountPreferences) SpaceSection(spaceID string) SpaceSectionPrefs {
	if spaceID == "" || len(p.SpaceSections) == 0 {
		return SpaceSectionPrefs{}
	}
	return p.SpaceSections[spaceID]
}

func (p *AccountPreferences) UpdateSpaceSection(spaceID string, fn func(*SpaceSectionPrefs)) {
	if spaceID == "" || fn == nil {
		return
	}
	cur := p.SpaceSection(spaceID).Clone()
	fn(&cur)
	if cur.IsZero() {
		delete(p.SpaceSections, spaceID)
		if len(p.SpaceSections) == 0 {
			p.SpaceSections = nil
		}
		return
	}
	if p.SpaceSections == nil {
		p.SpaceSections = make(map[string]SpaceSectionPrefs)
	}
	p.SpaceSections[spaceID] = cur
}

func (p AccountPreferences) Clone() AccountPreferences {
	p.RoomFilterOrder = slices.Clone(p.RoomFilterOrder)
	if len(p.SpaceSections) > 0 {
		cloned := make(map[string]SpaceSectionPrefs, len(p.SpaceSections))
		for k, v := range p.SpaceSections {
			cloned[k] = v.Clone()
		}
		p.SpaceSections = cloned
	} else {
		p.SpaceSections = nil
	}
	p.HiddenStickerPacks = slices.Clone(p.HiddenStickerPacks)
	p.RecentStickers = slices.Clone(p.RecentStickers)
	p.RecentInlineEmoji = slices.Clone(p.RecentInlineEmoji)
	p.RecentReactions = slices.Clone(p.RecentReactions)
	p.DirectoryServers = slices.Clone(p.DirectoryServers)
	p.Notifications.Rooms = maps.Clone(p.Notifications.Rooms)
	p.TranslationRooms = maps.Clone(p.TranslationRooms)
	return p
}

func (p *AccountPreferences) normalizeLoaded() {
	p.PresenceMode, p.AutoAwayMinutes = normalizePresence(p.PresenceMode, p.AutoAwayMinutes)
	switch p.RoomSort {
	case RoomSortActivity, RoomSortUnreadFirst, RoomSortName, RoomSortSpace:
	default:
		p.RoomSort = RoomSortActivity
	}
	switch p.RoomFilter.Kind {
	case RoomKindAll, RoomKindDirect, RoomKindGroup:
	default:
		p.RoomFilter.Kind = RoomKindAll
	}
	switch p.DirectCalls.Policy {
	case DirectCallDirectChats, DirectCallOff, DirectCallAllRooms:
	default:
		p.DirectCalls.Policy = DirectCallDirectChats
	}
	switch p.IgnoredMessages {
	case IgnoredMessagesHide, IgnoredMessagesPlaceholder, IgnoredMessagesWithSender:
	default:
		p.IgnoredMessages = IgnoredMessagesHide
	}
	p.TranslationRooms = normalizeTranslationRooms(p.TranslationRooms)
}

func ExtractAccountPreferences(legacy Preferences) AccountPreferences {
	p := AccountPreferences{
		LastSpace:                    legacy.LastSpace,
		HomeHideSpaceRooms:           legacy.HomeHideSpaceRooms,
		RoomSort:                     legacy.RoomSort,
		RoomFilter:                   legacy.RoomFilter,
		LastStickerPack:              legacy.LastStickerPack,
		LastInlinePack:               legacy.LastInlinePack,
		HiddenStickerPacks:           legacy.HiddenStickerPacks,
		RecentStickers:               legacy.RecentStickers,
		RecentInlineEmoji:            legacy.RecentInlineEmoji,
		RecentReactions:              legacy.RecentReactions,
		DirectoryServers:             legacy.DirectoryServers,
		LastDirectoryServer:          legacy.LastDirectoryServer,
		Notifications:                legacy.Notifications,
		TranslationRooms:             legacy.Translation.Rooms,
		PresenceMode:                 legacy.PresenceMode,
		AutoAwayMinutes:              legacy.AutoAwayMinutes,
		PrivateReadReceipts:          legacy.PrivateReadReceipts,
		DisableTypingNotifications:   legacy.DisableTypingNotifications,
		DisableURLPreviews:           legacy.DisableURLPreviews,
		URLPreviewsInEncrypted:       legacy.URLPreviewsInEncrypted,
		NeverSendToUnverifiedDevices: legacy.NeverSendToUnverifiedDevices,
	}.Clone()
	if legacySec := (SpaceSectionPrefs{
		RoomsCollapsed:       legacy.RoomsCollapsed,
		LowPriorityCollapsed: legacy.LowPriorityCollapsed,
		LeftRoomsExpanded:    legacy.LeftRoomsExpanded,
		NotJoinedExpanded:    legacy.NotJoinedExpanded,
		CollapsedSubSpaces:   slices.Clone(legacy.CollapsedSubSpaces),
		CollapsedTags:        slices.Clone(legacy.CollapsedTags),
	}); !legacySec.IsZero() {
		targetSpace := legacy.LastSpace
		if targetSpace == "" {
			targetSpace = "__crychic_home__"
		}
		p.SpaceSections = map[string]SpaceSectionPrefs{targetSpace: legacySec}
	}
	p.normalizeLoaded()
	return p
}

func LoadAccountPreferences(dir string) AccountPreferences {
	p := DefaultAccountPreferences()
	if dir == "" {
		return p
	}
	raw, err := os.ReadFile(filepath.Join(dir, accountPrefsFile))
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return DefaultAccountPreferences()
	}
	p.normalizeLoaded()
	return p
}

func SaveAccountPreferences(dir string, prefs AccountPreferences) error {
	if dir == "" {
		return nil
	}
	saveAccountPrefsMu.Lock()
	defer saveAccountPrefsMu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(prefs, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	target := filepath.Join(dir, accountPrefsFile)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func LoadOrMigrateAccountPreferences(dir string, legacy Preferences) (AccountPreferences, bool, error) {
	if dir == "" {
		return ExtractAccountPreferences(legacy), false, nil
	}
	if _, err := os.Stat(filepath.Join(dir, accountPrefsFile)); err == nil {
		return LoadAccountPreferences(dir), false, nil
	} else if !os.IsNotExist(err) {
		return AccountPreferences{}, false, err
	}
	p := ExtractAccountPreferences(legacy)
	if err := SaveAccountPreferences(dir, p); err != nil {
		return AccountPreferences{}, false, err
	}
	return p, true, nil
}

// AccountPrefsStore owns live AccountPreferences with thread-safe reads, sequenced atomic
// persistence, and change subscriptions.
type AccountPrefsStore struct {
	dir string

	mu      sync.RWMutex
	prefs   AccountPreferences
	seq     uint64
	nextSub uint64
	subs    map[uint64]func(AccountPreferences)
	onErr   func(error)

	writeMu sync.Mutex
	written uint64
}

// NewAccountPrefsStore initializes a preference store backed by preferences.json in dir.
func NewAccountPrefsStore(dir string, initial AccountPreferences) *AccountPrefsStore {
	return &AccountPrefsStore{
		dir:   dir,
		prefs: initial.Clone(),
		subs:  make(map[uint64]func(AccountPreferences)),
	}
}

// SetErrorHandler registers a callback invoked when background persistence fails.
func (s *AccountPrefsStore) SetErrorHandler(fn func(error)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onErr = fn
	s.mu.Unlock()
}

// Get returns a deep copy of the current preferences.
func (s *AccountPrefsStore) Get() AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	s.mu.RLock()
	snap := s.prefs.Clone()
	s.mu.RUnlock()
	return snap
}

// Update mutates preferences in memory and notifies subscribers without
// scheduling a disk write.
func (s *AccountPrefsStore) Update(fn func(*AccountPreferences)) AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	s.mu.Lock()
	if fn != nil {
		fn(&s.prefs)
	}
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	notifyAccountSubs(subs, snap)
	return snap
}

// Save mutates preferences, schedules a sequenced atomic write to disk, and
// notifies subscribers.
func (s *AccountPrefsStore) Save(fn func(*AccountPreferences)) AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	s.mu.Lock()
	if fn != nil {
		fn(&s.prefs)
	}
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	go s.write(seq, snap.Clone())
	notifyAccountSubs(subs, snap)
	return snap
}

// Flush synchronously writes the latest preferences snapshot to disk.
func (s *AccountPrefsStore) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	s.mu.Unlock()
	s.write(seq, snap)
}

// Subscribe registers fn to run on preference updates and returns an
// unsubscribe function.
func (s *AccountPrefsStore) Subscribe(fn func(AccountPreferences)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

// AcceptsNotification reports whether this device announces a message in
// roomID under the stored per-room notification overrides.
func (s *AccountPrefsStore) AcceptsNotification(roomID string, highlight bool) bool {
	if s == nil {
		return true
	}
	s.mu.RLock()
	override := s.prefs.Notifications.Rooms[roomID]
	s.mu.RUnlock()
	return AcceptsNotification(override, highlight)
}

// SetNotificationsEnabled updates Notifications.Enabled and persists if it
// changed. It reports whether the value changed.
func (s *AccountPrefsStore) SetNotificationsEnabled(enabled bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.prefs.Notifications.Enabled == enabled {
		s.mu.Unlock()
		return false
	}
	s.prefs.Notifications.Enabled = enabled
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	go s.write(seq, snap)
	notifyAccountSubs(subs, snap)
	return true
}

func (s *AccountPrefsStore) write(seq uint64, snap AccountPreferences) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if seq <= s.written {
		return
	}
	s.written = seq
	if err := SaveAccountPreferences(s.dir, snap); err != nil {
		s.mu.RLock()
		onErr := s.onErr
		s.mu.RUnlock()
		if onErr != nil {
			onErr(err)
		}
	}
}

func (s *AccountPrefsStore) snapshotSubsLocked() []func(AccountPreferences) {
	if len(s.subs) == 0 {
		return nil
	}
	out := make([]func(AccountPreferences), 0, len(s.subs))
	for _, fn := range s.subs {
		out = append(out, fn)
	}
	return out
}

func notifyAccountSubs(subs []func(AccountPreferences), snap AccountPreferences) {
	for _, fn := range subs {
		fn(snap.Clone())
	}
}
