// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	accountPrefsFile = "preferences.json"

	SettingNotificationRooms     = "notifications.rooms"
	SettingTranslationRooms      = "translation.rooms"
	SettingSpaceSections         = "state.sidebar.sections"
	SettingPublicRoomSearchRooms = "state.search.public_rooms"
)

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
	PublicRoomSearchRooms        map[string]RoomSearchOverride   `json:"public_room_search_rooms,omitempty"`
	PresenceMode                 PresenceMode                    `json:"presence_mode,omitempty"`
	AutoAwayMinutes              int                             `json:"auto_away_minutes"`
	PrivateReadReceipts          bool                            `json:"private_read_receipts,omitzero"`
	IgnoredMessages              IgnoredMessageMode              `json:"ignored_messages,omitempty"`
	DisableTypingNotifications   bool                            `json:"disable_typing_notifications,omitzero"`
	DisableURLPreviews           bool                            `json:"disable_url_previews,omitzero"`
	URLPreviewsInEncrypted       bool                            `json:"url_previews_in_encrypted,omitzero"`
	NeverSendToUnverifiedDevices bool                            `json:"never_send_to_unverified_devices,omitzero"`
	DirectCalls                  DirectCallPrefs                 `json:"direct_calls,omitzero"`
	// PushEndpoint is where the homeserver sends this device's push messages,
	// kept until it confirms that it stopped.
	PushEndpoint string `json:"push_endpoint,omitempty"`
	PushReceipt  string `json:"push_receipt,omitempty"`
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
	p.PublicRoomSearchRooms = maps.Clone(p.PublicRoomSearchRooms)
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

// AccountPrefsStore owns one account's live AccountPreferences: thread-safe
// reads, saving to the settings database, settings.json overrides, and change
// subscriptions.
type AccountPrefsStore struct {
	*layeredStore[AccountPreferences]
	notifyRooms           map[string]RoomNotifyOverride
	translationRooms      map[string]RoomTranslationPrefs
	spaceSections         map[string]SpaceSectionPrefs
	publicRoomSearchRooms map[string]RoomSearchOverride
}

func (s *AccountPrefsStore) syncEntryCaches() {
	s.mu.Lock()
	s.notifyRooms = decodeEntryMap[RoomNotifyOverride](s.entries[SettingNotificationRooms])
	s.translationRooms = decodeEntryMap[RoomTranslationPrefs](s.entries[SettingTranslationRooms])
	s.spaceSections = decodeEntryMap[SpaceSectionPrefs](s.entries[SettingSpaceSections])
	s.publicRoomSearchRooms = decodeEntryMap[RoomSearchOverride](s.entries[SettingPublicRoomSearchRooms])
	s.mu.Unlock()
}

// NewAccountPrefsStore holds initial for the account scope in db, writing
// changes there; with a nil db, changes stay in memory.
func NewAccountPrefsStore(db *SettingsDB, scope string, initial AccountPreferences) *AccountPrefsStore {
	s := &AccountPrefsStore{layeredStore: newLayeredStore(db, scope, accountSetting, DefaultAccountPreferences, AccountPreferences.Clone, initial)}
	s.syncEntryCaches()
	return s
}

// OpenAccountPrefsStore loads the settings of the account accountID from db.
// The first time, it moves them there from legacy: the account's older
// preferences file, or a single-account install's device preferences.
// warn receives saved values that no longer fit their setting.
func OpenAccountPrefsStore(ctx context.Context, db *SettingsDB, accountID string, legacy func() (AccountPreferences, error), warn func(error)) (*AccountPrefsStore, error) {
	if accountID == GlobalScope {
		return nil, errors.New("an account needs an ID")
	}
	s := NewAccountPrefsStore(db, accountID, DefaultAccountPreferences())
	var imported bool
	var err error
	if db != nil {
		imported, err = db.Imported(ctx, accountID)
		if err != nil {
			return nil, err
		}
	}
	if !imported {
		p := DefaultAccountPreferences()
		if legacy != nil {
			p, err = legacy()
			if err != nil {
				return nil, err
			}
		}
		if db == nil {
			return NewAccountPrefsStore(nil, accountID, p), nil
		}
		def := DefaultAccountPreferences()
		rows, entries := splitSettings(accountSetting, &def, &p, warn)
		if err := db.Import(ctx, accountID, rows, entries); err != nil {
			return nil, err
		}
	}
	s.setErrorHandler(warn)
	err = s.load(ctx)
	s.setErrorHandler(nil)
	if err == nil {
		s.syncEntryCaches()
	}
	return s, err
}

// SetErrorHandler registers a callback invoked when saving fails.
func (s *AccountPrefsStore) SetErrorHandler(fn func(error)) {
	if s != nil {
		s.setErrorHandler(fn)
	}
}

// Get returns a deep copy of the current preferences.
func (s *AccountPrefsStore) Get() AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	return s.get()
}

// Update changes preferences in memory and notifies subscribers; the change
// is saved with the next Save or Flush.
func (s *AccountPrefsStore) Update(fn func(*AccountPreferences)) AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	return s.update(fn)
}

// Save changes preferences, saves the change in the background, and notifies
// subscribers.
func (s *AccountPrefsStore) Save(fn func(*AccountPreferences)) AccountPreferences {
	if s == nil {
		return DefaultAccountPreferences()
	}
	return s.save(fn)
}

// Flush saves pending changes before returning.
func (s *AccountPrefsStore) Flush() {
	if s != nil {
		s.write()
	}
}

// Subscribe registers fn to run on preference updates and returns an
// unsubscribe function.
func (s *AccountPrefsStore) Subscribe(fn func(AccountPreferences)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	return s.subscribe(fn)
}

// SubscribeEntry registers fn to run when a per-entry setting key changes.
func (s *AccountPrefsStore) SubscribeEntry(fn func(key string)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	return s.subscribeEntry(fn)
}

// RoomNotifyOverride returns this device's notification override for roomID.
func (s *AccountPrefsStore) RoomNotifyOverride(roomID string) RoomNotifyOverride {
	if s == nil {
		return RoomNotifyFollow
	}
	s.mu.RLock()
	override := s.notifyRooms[roomID]
	s.mu.RUnlock()
	return override
}

// RoomNotifyOverrides returns a copy of all per-room notification overrides.
func (s *AccountPrefsStore) RoomNotifyOverrides() map[string]RoomNotifyOverride {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.notifyRooms)
}

// SetRoomNotifyOverride saves override for roomID, deleting the entry when it
// is RoomNotifyFollow.
func (s *AccountPrefsStore) SetRoomNotifyOverride(roomID string, override RoomNotifyOverride) bool {
	if s == nil || roomID == "" {
		return false
	}
	return writeEntry(s.layeredStore, SettingNotificationRooms, roomID, &s.notifyRooms, override, override == RoomNotifyFollow, true)
}

// PublicRoomSearchOverride returns the saved search method override for roomID.
func (s *AccountPrefsStore) PublicRoomSearchOverride(roomID string) RoomSearchOverride {
	if s == nil {
		return RoomSearchDefault
	}
	s.mu.RLock()
	override := s.publicRoomSearchRooms[roomID]
	s.mu.RUnlock()
	return override
}

// SetPublicRoomSearchOverride saves override for roomID, deleting the entry
// when it is RoomSearchDefault.
func (s *AccountPrefsStore) SetPublicRoomSearchOverride(roomID string, override RoomSearchOverride) bool {
	if s == nil || roomID == "" {
		return false
	}
	return writeEntry(s.layeredStore, SettingPublicRoomSearchRooms, roomID, &s.publicRoomSearchRooms, override, override == RoomSearchDefault, true)
}

// TranslationRoom returns the translation overrides for roomID.
func (s *AccountPrefsStore) TranslationRoom(roomID string) RoomTranslationPrefs {
	if s == nil {
		return RoomTranslationPrefs{}
	}
	s.mu.RLock()
	p := s.translationRooms[roomID]
	s.mu.RUnlock()
	return p
}

// TranslationRooms returns a copy of all per-room translation overrides.
func (s *AccountPrefsStore) TranslationRooms() map[string]RoomTranslationPrefs {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return maps.Clone(s.translationRooms)
}

// SetTranslationRoom saves prefs for roomID, deleting the entry when empty.
func (s *AccountPrefsStore) SetTranslationRoom(roomID string, prefs RoomTranslationPrefs) bool {
	if s == nil || roomID == "" {
		return false
	}
	prefs.SourceLanguage = strings.TrimSpace(prefs.SourceLanguage)
	prefs.TargetLanguage = strings.TrimSpace(prefs.TargetLanguage)
	prefs.SendTargetLanguage = strings.TrimSpace(prefs.SendTargetLanguage)
	remove := prefs.SourceLanguage == "" && prefs.TargetLanguage == "" && prefs.SendTargetLanguage == "" && !prefs.AutoTranslate
	return writeEntry(s.layeredStore, SettingTranslationRooms, roomID, &s.translationRooms, prefs, remove, true)
}

// SpaceSection returns a copy of the saved sidebar section state for spaceID.
func (s *AccountPrefsStore) SpaceSection(spaceID string) SpaceSectionPrefs {
	if s == nil || spaceID == "" {
		return SpaceSectionPrefs{}
	}
	s.mu.RLock()
	sec := s.spaceSections[spaceID].Clone()
	s.mu.RUnlock()
	return sec
}

// UpdateSpaceSection applies fn to the sidebar section state of spaceID and
// saves only that entry.
func (s *AccountPrefsStore) UpdateSpaceSection(spaceID string, fn func(*SpaceSectionPrefs)) bool {
	if s == nil || spaceID == "" || fn == nil {
		return false
	}
	s.mu.RLock()
	cur := s.spaceSections[spaceID].Clone()
	s.mu.RUnlock()
	fn(&cur)
	return writeEntry(s.layeredStore, SettingSpaceSections, spaceID, &s.spaceSections, cur, cur.IsZero(), true)
}

// AcceptsNotification reports whether this device announces a message in
// roomID under the stored per-room notification overrides.
func (s *AccountPrefsStore) AcceptsNotification(roomID string, highlight bool) bool {
	if s == nil {
		return true
	}
	return AcceptsNotification(s.RoomNotifyOverride(roomID), highlight)
}

// SetNotificationsEnabled updates Notifications.Enabled and saves it if it
// changed. It reports whether the value changed.
func (s *AccountPrefsStore) SetNotificationsEnabled(enabled bool) bool {
	if s == nil || s.Get().Notifications.Enabled == enabled {
		return false
	}
	_, subs, changed := s.change(func(p *AccountPreferences) { p.Notifications.Enabled = enabled })
	if !changed {
		return false
	}
	go s.write()
	notify(subs, s.get(), AccountPreferences.Clone)
	return true
}

// Source reports where the setting key's value comes from.
func (s *AccountPrefsStore) Source(key string) SettingSource {
	if s == nil {
		return SourceDefault
	}
	return s.source(key)
}

// Value reads the setting key.
func (s *AccountPrefsStore) Value(key string) (jsontext.Value, bool) {
	if s == nil {
		return nil, false
	}
	return s.value(key)
}

// SetOverrides replaces the values settings.json sets for this account and
// reports whether the preferences changed.
func (s *AccountPrefsStore) SetOverrides(values map[string]jsontext.Value) bool {
	if s == nil {
		return false
	}
	return s.setOverrides(values)
}

// LegacyAccountSource reads what older versions kept for an account: the
// preferences.json in its config directory accountConfig, or, for the
// account a single-account install becomes (fromDevice), the account fields
// of the device's preferences.json in deviceConfig.
func LegacyAccountSource(accountConfig, deviceConfig string, fromDevice bool) func() (AccountPreferences, error) {
	return func() (AccountPreferences, error) {
		p := DefaultAccountPreferences()
		if accountConfig != "" {
			raw, err := os.ReadFile(filepath.Join(accountConfig, accountPrefsFile))
			if err == nil {
				if err := json.Unmarshal(raw, &p); err != nil {
					return AccountPreferences{}, err
				}
				p.normalizeLoaded()
				return p, nil
			}
			if !errors.Is(err, os.ErrNotExist) {
				return p, err
			}
		}
		if fromDevice {
			device, err := readLegacyPreferences(deviceConfig)
			if err != nil {
				return p, err
			}
			return ExtractAccountPreferences(device), nil
		}
		return p, nil
	}
}
