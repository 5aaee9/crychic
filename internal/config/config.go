// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ThemeMode is kept for migrating legacy preferences.json files.
type ThemeMode string

const (
	ThemeMocha ThemeMode = "mocha"
	ThemeLatte ThemeMode = "latte"
)

// SendKeyMode chooses which key sends a message in the composer.
type SendKeyMode string

const (
	// SendKeyEnter sends on Enter and inserts a newline on Shift+Enter.
	SendKeyEnter SendKeyMode = ""
	// SendKeyShiftEnter sends on Shift+Enter and inserts a newline on Enter.
	SendKeyShiftEnter SendKeyMode = "shift_enter"
	// SendKeyCtrlEnter sends on Ctrl+Enter and inserts a newline on Enter.
	SendKeyCtrlEnter SendKeyMode = "ctrl_enter"
)

// PublicRoomSearchMode chooses where message search runs for unencrypted
// public rooms by default.
type PublicRoomSearchMode string

const (
	// PublicRoomSearchServer searches public room messages on the homeserver.
	PublicRoomSearchServer PublicRoomSearchMode = ""
	// PublicRoomSearchLocal searches public room messages in the local index.
	PublicRoomSearchLocal PublicRoomSearchMode = "local"
)

// RoomSearchOverride overrides the default search method for one public room.
type RoomSearchOverride string

const (
	RoomSearchDefault RoomSearchOverride = ""
	RoomSearchServer  RoomSearchOverride = "server"
	RoomSearchLocal   RoomSearchOverride = "local"
)

// AppearanceMode chooses light, dark, or following the operating system.
type AppearanceMode string

const (
	AppearanceSystem AppearanceMode = ""
	AppearanceLight  AppearanceMode = "light"
	AppearanceDark   AppearanceMode = "dark"
)

// Contrast chooses a scheme's soft, standard or hard backgrounds.
type Contrast string

const (
	ContrastStandard Contrast = ""
	ContrastSoft     Contrast = "soft"
	ContrastHard     Contrast = "hard"
)

// AccentChoice selects an accent color override, or "" for the scheme's default.
type AccentChoice string

const (
	AccentDefault  AccentChoice = ""
	AccentBlue     AccentChoice = "blue"
	AccentLavender AccentChoice = "lavender"
	AccentMauve    AccentChoice = "mauve"
	AccentPink     AccentChoice = "pink"
	AccentRed      AccentChoice = "red"
	AccentPeach    AccentChoice = "peach"
	AccentYellow   AccentChoice = "yellow"
	AccentGreen    AccentChoice = "green"
	AccentTeal     AccentChoice = "teal"
	// AccentSystem follows the accent color the system reports.
	AccentSystem AccentChoice = "system"
)

// CustomAccent is the accent choice of the color rgb, as 0xRRGGBB.
func CustomAccent(rgb uint32) AccentChoice {
	return AccentChoice(fmt.Sprintf("#%06x", rgb&0xffffff))
}

// Custom returns the color a custom accent choice names, as 0xRRGGBB.
func (a AccentChoice) Custom() (uint32, bool) {
	s := string(a)
	if len(s) != 7 || s[0] != '#' {
		return 0, false
	}
	v, err := strconv.ParseUint(s[1:], 16, 32)
	return uint32(v), err == nil
}

// PresenceMode chooses the presence this device publishes.
type PresenceMode string

const (
	// PresenceAutomatic is online, turning away after AutoAwayMinutes without input.
	PresenceAutomatic PresenceMode = ""
	PresenceOnline    PresenceMode = "online"
	PresenceAway      PresenceMode = "away"
	PresenceOffline   PresenceMode = "offline"
)

// RoomSort chooses the order of rooms in the room sidebar.
type RoomSort string

const (
	RoomSortActivity    RoomSort = ""
	RoomSortUnreadFirst RoomSort = "unread_first"
	RoomSortName        RoomSort = "name"
	// RoomSortSpace follows the selected Matrix space's order; elsewhere it
	// sorts by activity.
	RoomSortSpace RoomSort = "space"
)

// RoomKind limits Home to direct chats or group rooms.
type RoomKind string

const (
	RoomKindAll    RoomKind = ""
	RoomKindDirect RoomKind = "direct"
	RoomKindGroup  RoomKind = "group"
)

// RoomFilter narrows the rooms listed in the room sidebar.
type RoomFilter struct {
	UnreadOnly   bool     `json:"unread_only,omitzero"`
	MentionsOnly bool     `json:"mentions_only,omitzero"`
	HideMuted    bool     `json:"hide_muted,omitzero"`
	Kind         RoomKind `json:"kind,omitempty"`
}

// AutoAwayChoices are the offered AutoAwayMinutes values; 0 never turns away.
var AutoAwayChoices = []int{0, 3, 5, 10, 30}

// Dirs are the directories nsgo gives the app for its ID (core.Scope.ConfigDir,
// DataDir, CacheDir and LogsDir): Config keeps its preferences, and Data its
// database and secrets. Config is Data where the system keeps settings with
// data, as on macOS and Windows.
type Dirs struct {
	Config string
	Data   string
	Cache  string
	Logs   string
}

// prefsFile holds the preferences in the config directory.
const prefsFile = "preferences.json"

// NotificationPrefs are how this device announces messages. Which messages
// notify is the account's push rules, shared by every device. Enabled is
// false only once the user turns them off here.
type NotificationPrefs struct {
	Enabled     bool `json:"enabled"`
	ShowContent bool `json:"show_content"`
	Sound       bool `json:"sound"`
	// Rooms narrows the notifications of rooms on this device, by room ID.
	Rooms map[string]RoomNotifyOverride `json:"rooms,omitempty"`
}

// RoomNotifyOverride narrows what a room announces on this device, on top
// of the account's push rules.
type RoomNotifyOverride string

const (
	RoomNotifyFollow   RoomNotifyOverride = ""
	RoomNotifyMentions RoomNotifyOverride = "mentions"
	RoomNotifyOff      RoomNotifyOverride = "off"
)

// RecentCustomItem stores a recently used sticker or inline custom emoji.
type RecentCustomItem struct {
	Shortcode string `json:"shortcode"`
	Body      string `json:"body,omitempty"`
	URL       string `json:"url"`
	MIME      string `json:"mime,omitempty"`
	Width     int    `json:"width,omitzero"`
	Height    int    `json:"height,omitzero"`
	Size      int64  `json:"size,omitzero"`
	PackRoom  string `json:"pack_room,omitempty"`
	PackKey   string `json:"pack_key,omitempty"`
	PackName  string `json:"pack_name,omitempty"`
	ImageInfo string `json:"image_info,omitempty"`
}

// HiddenStickerPack identifies a subscribed room image pack hidden from the picker.
type HiddenStickerPack struct {
	RoomID   string `json:"room_id"`
	StateKey string `json:"state_key,omitempty"`
}

// Preferences holds user-configurable UI and client settings.
type Preferences struct {
	// InterfaceScale sizes the whole interface, in percent.
	InterfaceScale      int `json:"interface_scale,omitzero"`
	ChatTextScale       int `json:"chat_text_scale,omitzero"`
	ChatImageScale      int `json:"chat_image_scale,omitzero"`
	ChatMessageGroupGap int `json:"chat_message_group_gap"`
	// FontFamily, ChatFontFamily, and MonoFontFamily name optional system font
	// families for the interface, chat messages/composer, and monospace text.
	// Empty strings use the platform default (or FontFamily for ChatFontFamily).
	FontFamily     string         `json:"font_family,omitempty"`
	ChatFontFamily string         `json:"chat_font_family,omitempty"`
	MonoFontFamily string         `json:"mono_font_family,omitempty"`
	Proxy          ProxyPrefs     `json:"proxy,omitzero"`
	Theme          ThemeMode      `json:"theme,omitempty"`
	Appearance     AppearanceMode `json:"appearance,omitempty"`
	// LightScheme and DarkScheme name the color scheme variant shown in
	// each appearance, "" for the default.
	LightScheme string       `json:"light_scheme,omitempty"`
	DarkScheme  string       `json:"dark_scheme,omitempty"`
	Contrast    Contrast     `json:"contrast,omitempty"`
	Accent      AccentChoice `json:"accent,omitempty"`
	// ColorScheme is kept for migrating legacy preferences.json files.
	ColorScheme string `json:"color_scheme,omitempty"`
	// Language is a BCP 47 tag (e.g. "en", "zh-Hans"), or "" to follow the OS.
	Language string `json:"language,omitempty"`
	// ShownLanguage is the language the window last showed, for notifications
	// that come without one.
	ShownLanguage string `json:"shown_language,omitempty"`
	// PushDistributor is the app that receives this device's push messages, by
	// its package name, or "" to only check for messages now and then.
	PushDistributor string `json:"push_distributor,omitempty"`
	// SendKey chooses which key sends a composer message.
	SendKey SendKeyMode `json:"send_key,omitempty"`
	// PublicRoomSearch chooses whether message search in unencrypted public
	// rooms queries the homeserver or the local index by default.
	PublicRoomSearch PublicRoomSearchMode `json:"public_room_search,omitempty"`
	// NoNameDisambiguation stops showing the user ID beside a display name
	// that another member of the room shares.
	NoNameDisambiguation bool `json:"no_name_disambiguation,omitzero"`
	// AutoSpacing adds visual spacing to displayed messages without changing their text.
	AutoSpacing bool `json:"auto_spacing,omitzero"`
	// HideJoinLeaves leaves members joining and leaving out of timelines and
	// room previews.
	HideJoinLeaves bool `json:"hide_join_leaves,omitzero"`
	// HideDeletedMessages leaves deleted message placeholders out of timelines
	// and room previews.
	HideDeletedMessages bool `json:"hide_deleted_messages,omitzero"`
	// LogLevel is a zerolog level name, or "" for info.
	LogLevel             string `json:"log_level,omitempty"`
	MediaCacheMB         int    `json:"media_cache_mb,omitzero"`
	MediaCacheMaxAgeDays int    `json:"media_cache_max_age_days,omitzero"`
	HistoryMaxAgeDays    int    `json:"history_max_age_days,omitzero"`
	MemoryCacheMB        int    `json:"memory_cache_mb,omitzero"`
	MemoryCacheItems     int    `json:"memory_cache_items,omitzero"`
	MemoryLimitEnabled   bool   `json:"memory_limit_enabled,omitzero"`
	MemoryLimitMB        int    `json:"memory_limit_mb,omitzero"`
	// Set to keep memory while the app is idle; the zero value gives it back.
	NoIdleReclaim bool `json:"no_idle_reclaim,omitzero"`
	// KeepSentMedia keeps a copy of each sent file in the media cache.
	KeepSentMedia        bool   `json:"keep_sent_media,omitzero"`
	ShowMembers          bool   `json:"show_members"`
	WindowWidth          int    `json:"window_width"`
	WindowHeight         int    `json:"window_height"`
	WindowX              int    `json:"window_x,omitzero"`
	WindowY              int    `json:"window_y,omitzero"`
	WindowPlaced         bool   `json:"window_placed,omitzero"`
	WindowMaximized      bool   `json:"window_maximized,omitzero"`
	LeftSidebarWidth     int    `json:"left_sidebar_width,omitzero"`
	SpaceRailCollapsed   bool   `json:"space_rail_collapsed,omitzero"`
	ComposerMarkdownMode bool   `json:"composer_markdown_mode,omitzero"`
	RightSidebarWidth    int    `json:"right_sidebar_width,omitzero"`
	LastHomeserver       string `json:"last_homeserver,omitempty"`
	LastSpace            string `json:"last_space,omitempty"`
	// HomeHideSpaceRooms leaves rooms that belong to a space out of Home.
	HomeHideSpaceRooms bool       `json:"home_hide_space_rooms,omitzero"`
	RoomSort           RoomSort   `json:"room_sort,omitempty"`
	RoomFilter         RoomFilter `json:"room_filter,omitzero"`
	// Calls holds the call settings.
	Calls CallPrefs `json:"calls,omitzero"`
	// CallPeers holds the call volume of users adjusted on this device, by user ID.
	CallPeers map[string]PeerAudio `json:"call_peers,omitempty"`
	// RoomHeaderActions orders the room header's toolbar buttons.
	RoomHeaderActions []string `json:"room_header_actions,omitempty"`
	// RoomsCollapsed, LowPriorityCollapsed and NotJoinedExpanded keep room sidebar sections folded or unfolded.
	RoomsCollapsed       bool `json:"rooms_collapsed,omitzero"`
	LowPriorityCollapsed bool `json:"low_priority_collapsed,omitzero"`
	LeftRoomsExpanded    bool `json:"left_rooms_expanded,omitzero"`
	NotJoinedExpanded    bool `json:"not_joined_expanded,omitzero"`
	// CollapsedSubSpaces lists the sub-spaces whose room sidebar group is collapsed.
	CollapsedSubSpaces []string `json:"collapsed_sub_spaces,omitempty"`
	// NoUpdateChecks stops the daily check for updates.
	NoUpdateChecks bool `json:"no_update_checks,omitzero"`
	// UpdateChannelSet records that the update channel was initialized from
	// the first official build, so later builds keep the user's choice.
	UpdateChannelSet bool `json:"update_channel_set,omitzero"`
	// CollapsedTags lists the user-defined room tags whose room sidebar section is collapsed.
	CollapsedTags     []string `json:"collapsed_tags,omitempty"`
	LastEmojiCategory string   `json:"last_emoji_category,omitempty"`
	LastStickerPack   string   `json:"last_sticker_pack,omitempty"`
	LastInlinePack    string   `json:"last_inline_pack,omitempty"`
	// LastPickerTab is the emoji picker tab last chosen: "emoji", "sticker" or "inline".
	LastPickerTab string `json:"last_picker_tab,omitempty"`
	// EmojiSkinTone is the global Fitzpatrick skin tone (0..5) applied to
	// skin-tone-capable Unicode emojis in the picker.
	EmojiSkinTone int `json:"emoji_skin_tone,omitzero"`
	// KeyboardHeightPortrait and KeyboardHeightLandscape remember the last
	// settled software keyboard height in points for each orientation so the
	// mobile emoji panel matches the keyboard even when opened without it.
	KeyboardHeightPortrait  int                 `json:"keyboard_height_portrait,omitzero"`
	KeyboardHeightLandscape int                 `json:"keyboard_height_landscape,omitzero"`
	HiddenStickerPacks      []HiddenStickerPack `json:"hidden_sticker_packs,omitempty"`
	RecentStickers          []RecentCustomItem  `json:"recent_stickers,omitempty"`
	RecentInlineEmoji       []RecentCustomItem  `json:"recent_inline_emoji,omitempty"`
	RecentReactions         []string            `json:"recent_reactions,omitempty"`
	// DirectoryServers lists the other servers saved for room directory
	// search, in the order they were added.
	DirectoryServers []string `json:"directory_servers,omitempty"`
	// LastDirectoryServer is the server whose room directory was searched
	// last, "" for the user's own.
	LastDirectoryServer string             `json:"last_directory_server,omitempty"`
	Notifications       NotificationPrefs  `json:"notifications"`
	Translation         TranslationPrefs   `json:"translation"`
	Transcription       TranscriptionPrefs `json:"transcription"`
	// DeveloperMode is on by default; tapping Version in About five times toggles it.
	DeveloperMode              bool         `json:"developer_mode"`
	ShowProperties             bool         `json:"show_properties,omitzero"`
	PresenceMode               PresenceMode `json:"presence_mode,omitempty"`
	AutoAwayMinutes            int          `json:"auto_away_minutes"`
	PrivateReadReceipts        bool         `json:"private_read_receipts,omitzero"`
	DisableTypingNotifications bool         `json:"disable_typing_notifications,omitzero"`
	// DisableURLPreviews stops asking the homeserver to preview links;
	// URLPreviewsInEncrypted also asks for links from encrypted rooms.
	DisableURLPreviews     bool `json:"disable_url_previews,omitzero"`
	URLPreviewsInEncrypted bool `json:"url_previews_in_encrypted,omitzero"`
	// NeverSendToUnverifiedDevices withholds room keys from devices their
	// owner has not cross-signed (MSC4153).
	NeverSendToUnverifiedDevices bool `json:"never_send_to_unverified_devices,omitzero"`
	// KeepIdentifiersInReports exports diagnostics and crash reports without
	// replacing identifiers and the home directory.
	KeepIdentifiersInReports bool `json:"keep_identifiers_in_reports,omitzero"`
	// HideBackgroundAccountUnreadBadge hides the combined unread count pill for
	// background accounts on the sidebar account switcher trigger.
	HideBackgroundAccountUnreadBadge bool `json:"hide_background_account_unread_badge,omitzero"`
}

// Clone returns a deep copy of p safe to pass to background goroutines.
func (p Preferences) Clone() Preferences {
	p.Proxy = p.Proxy.Clone()
	p.CollapsedTags = slices.Clone(p.CollapsedTags)
	p.RoomHeaderActions = slices.Clone(p.RoomHeaderActions)
	p.CollapsedSubSpaces = slices.Clone(p.CollapsedSubSpaces)
	p.HiddenStickerPacks = slices.Clone(p.HiddenStickerPacks)
	if p.RecentStickers != nil {
		p.RecentStickers = append([]RecentCustomItem(nil), p.RecentStickers...)
	}
	if p.RecentInlineEmoji != nil {
		p.RecentInlineEmoji = append([]RecentCustomItem(nil), p.RecentInlineEmoji...)
	}
	p.RecentReactions = slices.Clone(p.RecentReactions)
	p.DirectoryServers = slices.Clone(p.DirectoryServers)
	p.Translation.Providers = slices.Clone(p.Translation.Providers)
	for index := range p.Translation.Providers {
		p.Translation.Providers[index].HeaderCredentials = maps.Clone(p.Translation.Providers[index].HeaderCredentials)
	}
	if p.Translation.Rooms != nil {
		p.Translation.Rooms = maps.Clone(p.Translation.Rooms)
	}
	if p.Notifications.Rooms != nil {
		p.Notifications.Rooms = maps.Clone(p.Notifications.Rooms)
	}
	p.CallPeers = maps.Clone(p.CallPeers)
	return p
}

const (
	DefaultInterfaceScale      = 100
	MinInterfaceScale          = 80
	MaxInterfaceScale          = 150
	InterfaceScaleStep         = 10
	DefaultChatTextScale       = 100
	MinChatTextScale           = 75
	MaxChatTextScale           = 150
	ChatTextScaleStep          = 5
	DefaultChatImageScale      = 100
	MinChatImageScale          = 50
	MaxChatImageScale          = 200
	ChatImageScaleStep         = 10
	DefaultChatMessageGroupGap = 14
	MinChatMessageGroupGap     = 0
	MaxChatMessageGroupGap     = 32
	ChatMessageGroupGapStep    = 2
)

func normalizeChatScale(v, fallback, lo, hi, step int) int {
	if v <= 0 {
		return fallback
	}
	v = min(hi, max(lo, v))
	return lo + (v-lo+step/2)/step*step
}

func NormalizeInterfaceScale(v int) int {
	return normalizeChatScale(v, DefaultInterfaceScale, MinInterfaceScale, MaxInterfaceScale, InterfaceScaleStep)
}

func NormalizeChatTextScale(v int) int {
	return normalizeChatScale(v, DefaultChatTextScale, MinChatTextScale, MaxChatTextScale, ChatTextScaleStep)
}

func NormalizeChatImageScale(v int) int {
	return normalizeChatScale(v, DefaultChatImageScale, MinChatImageScale, MaxChatImageScale, ChatImageScaleStep)
}

func NormalizeChatMessageGroupGap(v int) int {
	v = min(MaxChatMessageGroupGap, max(MinChatMessageGroupGap, v))
	return MinChatMessageGroupGap + (v-MinChatMessageGroupGap+ChatMessageGroupGapStep/2)/ChatMessageGroupGapStep*ChatMessageGroupGapStep
}

// NormalizeFontFamily trims a single system font family name, returning "" when
// empty or containing characters that would break a CSS font-family list.
func NormalizeFontFamily(name string) string {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, ",\"\r\n") {
		return ""
	}
	return name
}

func quoteFontFamily(name string) string {
	return `"` + name + `"`
}

// FormatUIFontStack formats a CSS font-family stack for the interface font,
// returning "" when no custom family is set so platform defaults apply.
func FormatUIFontStack(ui string) string {
	ui = NormalizeFontFamily(ui)
	if ui == "" {
		return ""
	}
	return quoteFontFamily(ui) + ", system-ui"
}

// FormatChatFontStack formats a CSS font-family stack for chat content, falling
// back through the custom UI font (if any) and system-ui.
func FormatChatFontStack(chat, ui string) string {
	chat = NormalizeFontFamily(chat)
	ui = NormalizeFontFamily(ui)
	if chat == "" {
		return FormatUIFontStack(ui)
	}
	if ui == "" || strings.EqualFold(chat, ui) {
		return quoteFontFamily(chat) + ", system-ui"
	}
	return quoteFontFamily(chat) + ", " + quoteFontFamily(ui) + ", system-ui"
}

// FormatMonoFontStack formats a CSS font-family stack for monospace text,
// returning "monospace" when no custom family is set.
func FormatMonoFontStack(mono string) string {
	mono = NormalizeFontFamily(mono)
	if mono == "" {
		return "monospace"
	}
	return quoteFontFamily(mono) + ", monospace"
}

// CallPrefs are the call settings.
type CallPrefs struct {
	CameraDevice string `json:"camera_device,omitempty"`
	CameraHeight int    `json:"camera_height,omitempty"`
	CameraFPS    int    `json:"camera_fps,omitempty"`
	ScreenHeight int    `json:"screen_height,omitempty"`
	ScreenFPS    int    `json:"screen_fps,omitempty"`
	// ScreenAudio includes system audio when starting a screen share.
	ScreenAudio bool `json:"screen_audio,omitzero"`

	// InputDevice and OutputDevice are device IDs, "" for the system's.
	InputDevice  string `json:"input_device,omitempty"`
	OutputDevice string `json:"output_device,omitempty"`
	// Set to skip the platform's voice processing; the zero value keeps it on.
	NoEchoCancellation bool `json:"no_echo_cancellation,omitzero"`
	NoNoiseSuppression bool `json:"no_noise_suppression,omitzero"`
	NoAutoGain         bool `json:"no_auto_gain,omitzero"`
	// NoPeerLevelling leaves other members at the loudness they send.
	NoPeerLevelling bool `json:"no_peer_levelling,omitzero"`
	// PushToTalk sends audio only while PushToTalkKey is held.
	PushToTalk    bool   `json:"push_to_talk,omitzero"`
	PushToTalkKey string `json:"push_to_talk_key,omitempty"`
	// SilentRingtone keeps incoming calls from ringing.
	SilentRingtone bool `json:"silent_ringtone,omitzero"`
	// SilentCallCues keeps join and leave sounds out of calls.
	SilentCallCues bool `json:"silent_call_cues,omitzero"`
}

// PeerAudio is how loud one user plays in calls on this device.
type PeerAudio struct {
	// Volume scales the user's voice, 1 being unchanged.
	Volume float32 `json:"volume"`
	Muted  bool    `json:"muted,omitzero"`
}

// DefaultPeerAudio is the setting of a user nobody has adjusted.
var DefaultPeerAudio = PeerAudio{Volume: 1}

// Gain is the volume the user plays at.
func (p PeerAudio) Gain() float32 {
	if p.Muted {
		return 0
	}
	return p.Volume
}

func DefaultPreferences() Preferences {
	return Preferences{
		Calls:                CallPrefs{CameraHeight: 720, CameraFPS: 30, ScreenHeight: 1440, ScreenFPS: 30},
		InterfaceScale:       DefaultInterfaceScale,
		ChatTextScale:        DefaultChatTextScale,
		ChatImageScale:       DefaultChatImageScale,
		ChatMessageGroupGap:  DefaultChatMessageGroupGap,
		Appearance:           AppearanceSystem,
		Accent:               AccentDefault,
		MediaCacheMB:         1024, // 1 GB global media cache limit
		MediaCacheMaxAgeDays: DefaultMediaCacheMaxAgeDays,
		HistoryMaxAgeDays:    DefaultHistoryMaxAgeDays,
		MemoryCacheMB:        128,
		MemoryCacheItems:     2048,
		MemoryLimitMB:        DefaultMemoryLimitMB,
		ShowMembers:          true,
		WindowWidth:          1180,
		WindowHeight:         760,
		LeftSidebarWidth:     256,
		RightSidebarWidth:    318,
		LastHomeserver:       "https://matrix.org",
		Notifications:        NotificationPrefs{Enabled: true, ShowContent: true, Sound: true},
		AutoAwayMinutes:      5,
		DeveloperMode:        true,
		Translation:          TranslationPrefs{CacheEnabled: true},
		Transcription:        TranscriptionPrefs{AttachOnSend: true},
	}
}

// EnsureDirs creates d's directories.
func EnsureDirs(d Dirs) error {
	for _, p := range []string{d.Config, d.Data, d.Cache, d.Logs} {
		if p == "" {
			return errors.New("the system gives the app no directory for its files")
		}
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func readLegacyPreferences(dir string) (Preferences, error) {
	prefs := DefaultPreferences()
	raw, err := os.ReadFile(filepath.Join(dir, prefsFile))
	if errors.Is(err, os.ErrNotExist) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return Preferences{}, err
	}
	var legacy struct {
		ShowProperties        *bool `json:"show_properties"`
		ShowMessageProperties *bool `json:"show_message_properties"`
	}
	if json.Unmarshal(raw, &legacy) == nil && legacy.ShowProperties == nil && legacy.ShowMessageProperties != nil {
		prefs.ShowProperties = *legacy.ShowMessageProperties
	}
	if prefs.Appearance == "" {
		switch prefs.Theme {
		case ThemeLatte:
			prefs.Appearance = AppearanceLight
		case ThemeMocha:
			prefs.Appearance = AppearanceDark
		}
	}
	if prefs.ColorScheme != "" {
		migrateColorScheme(&prefs)
	}
	normalizePreferences(&prefs)
	prefs.MemoryCacheMB = prefs.EffectiveMemoryCacheMB()
	return prefs, nil
}

// normalizePreferences brings each field into its allowed range, and applies
// the rules between fields.
func normalizePreferences(prefs *Preferences) {
	switch prefs.Appearance {
	case AppearanceSystem, AppearanceLight, AppearanceDark:
	default:
		prefs.Appearance = AppearanceSystem
	}
	switch prefs.Contrast {
	case ContrastStandard, ContrastSoft, ContrastHard:
	default:
		prefs.Contrast = ContrastStandard
	}
	switch prefs.Accent {
	case AccentDefault, AccentBlue, AccentLavender, AccentMauve, AccentPink, AccentRed, AccentPeach, AccentYellow, AccentGreen, AccentTeal, AccentSystem:
	default:
		if rgb, ok := prefs.Accent.Custom(); ok {
			prefs.Accent = CustomAccent(rgb)
		} else {
			prefs.Accent = AccentDefault
		}
	}
	prefs.InterfaceScale = NormalizeInterfaceScale(prefs.InterfaceScale)
	prefs.ChatTextScale = NormalizeChatTextScale(prefs.ChatTextScale)
	prefs.ChatImageScale = NormalizeChatImageScale(prefs.ChatImageScale)
	prefs.ChatMessageGroupGap = NormalizeChatMessageGroupGap(prefs.ChatMessageGroupGap)
	prefs.FontFamily = NormalizeFontFamily(prefs.FontFamily)
	prefs.ChatFontFamily = NormalizeFontFamily(prefs.ChatFontFamily)
	prefs.MonoFontFamily = NormalizeFontFamily(prefs.MonoFontFamily)
	prefs.Language = strings.TrimSpace(prefs.Language)
	switch prefs.SendKey {
	case SendKeyEnter, SendKeyShiftEnter, SendKeyCtrlEnter:
	default:
		prefs.SendKey = SendKeyEnter
	}
	switch prefs.PublicRoomSearch {
	case PublicRoomSearchServer, PublicRoomSearchLocal:
	default:
		prefs.PublicRoomSearch = PublicRoomSearchServer
	}
	prefs.Translation.normalizeLoaded()
	prefs.Proxy.normalizeLoaded()
	if prefs.MediaCacheMB != MediaCacheUnlimited && (prefs.MediaCacheMB < 128 || prefs.MediaCacheMB > 8192) {
		prefs.MediaCacheMB = 1024
	}
	if prefs.MediaCacheMaxAgeDays != MediaCacheAgeUnlimited && (prefs.MediaCacheMaxAgeDays < MinMediaCacheMaxAgeDays || prefs.MediaCacheMaxAgeDays > MaxMediaCacheMaxAgeDays) {
		prefs.MediaCacheMaxAgeDays = DefaultMediaCacheMaxAgeDays
	}
	if prefs.HistoryMaxAgeDays != HistoryAgeUnlimited && (prefs.HistoryMaxAgeDays < MinHistoryMaxAgeDays || prefs.HistoryMaxAgeDays > MaxHistoryMaxAgeDays) {
		prefs.HistoryMaxAgeDays = DefaultHistoryMaxAgeDays
	}
	if prefs.MemoryCacheMB < MinMemoryCacheMB || prefs.MemoryCacheMB > MaxMemoryCacheMB {
		prefs.MemoryCacheMB = 128
	}
	if prefs.MemoryCacheItems < MinMemoryCacheItems || prefs.MemoryCacheItems > MaxMemoryCacheItems {
		prefs.MemoryCacheItems = 2048
	}
	if prefs.MemoryLimitMB < MinMemoryLimitMB || prefs.MemoryLimitMB > MaxMemoryLimitMB {
		prefs.MemoryLimitMB = DefaultMemoryLimitMB
	}

	defaults := DefaultPreferences()
	if prefs.WindowWidth < 640 {
		prefs.WindowWidth = defaults.WindowWidth
	}
	if prefs.WindowHeight < 480 {
		prefs.WindowHeight = defaults.WindowHeight
	}
	if prefs.LeftSidebarWidth < 180 || prefs.LeftSidebarWidth > 420 {
		prefs.LeftSidebarWidth = 256
	}
	if prefs.RightSidebarWidth < 240 || prefs.RightSidebarWidth > 520 {
		prefs.RightSidebarWidth = 318
	}
	prefs.PresenceMode, prefs.AutoAwayMinutes = normalizePresence(prefs.PresenceMode, prefs.AutoAwayMinutes)
}

func normalizePresence(mode PresenceMode, minutes int) (PresenceMode, int) {
	switch mode {
	case PresenceAutomatic, PresenceOnline, PresenceAway, PresenceOffline:
	default:
		mode = PresenceAutomatic
	}
	if !slices.Contains(AutoAwayChoices, minutes) {
		minutes = 5
	}
	return mode, minutes
}

// MediaCacheUnlimited is the MediaCacheMB that lifts the disk media cache
// limit. It is not 0, which omitempty drops from the saved preferences.
const MediaCacheUnlimited = -1

// MediaCacheBytes is the disk media cache limit of mb in bytes, 0 when
// unlimited.
func MediaCacheBytes(mb int) int64 {
	if mb == MediaCacheUnlimited {
		return 0
	}
	return int64(mb) << 20
}

// MediaCacheAgeUnlimited is the MediaCacheMaxAgeDays that disables media cache
// expiration. It is not 0, which omitempty drops from the saved preferences.
const (
	DefaultMediaCacheMaxAgeDays = 30
	MinMediaCacheMaxAgeDays     = 1
	MaxMediaCacheMaxAgeDays     = 3650
	MediaCacheAgeUnlimited      = -1
)

// MediaCacheMaxAge returns the disk media cache retention duration of days, or
// 0 when expiration is disabled.
func MediaCacheMaxAge(days int) time.Duration {
	if days == MediaCacheAgeUnlimited {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}

// HistoryAgeUnlimited is the HistoryMaxAgeDays that keeps message history
// indefinitely. It is not 0, which omitempty drops from the saved preferences.
const (
	DefaultHistoryMaxAgeDays = HistoryAgeUnlimited
	MinHistoryMaxAgeDays     = 1
	MaxHistoryMaxAgeDays     = 3650
	HistoryAgeUnlimited      = -1
)

// HistoryMaxAge returns the local message history retention duration of days,
// or 0 when message history does not expire.
func HistoryMaxAge(days int) time.Duration {
	if days == HistoryAgeUnlimited {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}

// Bounds of the in-memory media cache's preferences.
const (
	MinMemoryCacheMB    = 32
	MaxMemoryCacheMB    = 1024
	MinMemoryCacheItems = 256
	MaxMemoryCacheItems = 16384
)

// Bounds of the Go runtime memory limit, a developer option.
const (
	DefaultMemoryLimitMB               = 2048
	MinMemoryLimitMB                   = 128
	MaxMemoryLimitMB                   = 2048
	MemoryLimitMediaCacheDivisor       = 4
	MemoryLimitForcesMediaCacheBelowMB = 256
)

// legacySchemes maps the single color scheme older versions saved to the
// dark and light variants and contrast that showed it.
var legacySchemes = map[string]struct {
	dark, light string
	contrast    Contrast
}{
	"catppuccin":           {"catppuccin-mocha", "catppuccin-latte", ContrastStandard},
	"catppuccin-frappe":    {"catppuccin-frappe", "catppuccin-latte", ContrastStandard},
	"catppuccin-macchiato": {"catppuccin-macchiato", "catppuccin-latte", ContrastStandard},
	"rose-pine":            {"rose-pine", "rose-pine-dawn", ContrastStandard},
	"rose-pine-moon":       {"rose-pine-moon", "rose-pine-dawn", ContrastStandard},
	"tokyo-night":          {"tokyo-night", "tokyo-night-day", ContrastStandard},
	"tokyo-night-storm":    {"tokyo-night-storm", "tokyo-night-day", ContrastStandard},
	"tokyo-night-moon":     {"tokyo-night-moon", "tokyo-night-day", ContrastStandard},
	"dracula":              {"dracula", "alucard", ContrastStandard},
	"nord":                 {"nord", "nord-light", ContrastStandard},
	"gruvbox":              {"gruvbox-dark", "gruvbox-light", ContrastStandard},
	"gruvbox-hard":         {"gruvbox-dark", "gruvbox-light", ContrastHard},
	"gruvbox-soft":         {"gruvbox-dark", "gruvbox-light", ContrastSoft},
	"everforest":           {"everforest-dark", "everforest-light", ContrastStandard},
	"everforest-hard":      {"everforest-dark", "everforest-light", ContrastHard},
	"everforest-soft":      {"everforest-dark", "everforest-light", ContrastSoft},
	"graphite":             {"graphite", "graphite-light", ContrastStandard},
}

func migrateColorScheme(p *Preferences) {
	if s, ok := legacySchemes[p.ColorScheme]; ok && p.DarkScheme == "" && p.LightScheme == "" {
		p.DarkScheme, p.LightScheme, p.Contrast = s.dark, s.light, s.contrast
	}
	p.ColorScheme = ""
}

// EffectiveMemoryCacheMB applies the heap budget without replacing the configured size.
func (p *Preferences) EffectiveMemoryCacheMB() int {
	if p.MemoryLimitEnabled && p.MemoryLimitMB < MemoryLimitForcesMediaCacheBelowMB {
		return min(max(p.MemoryLimitMB/MemoryLimitMediaCacheDivisor, MinMemoryCacheMB), MaxMemoryCacheMB)
	}
	return p.MemoryCacheMB
}
