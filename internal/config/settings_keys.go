// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"strings"
)

type devPrefs = Preferences
type accPrefs = AccountPreferences

func checkFontFamily(v string) error {
	if v != "" && NormalizeFontFamily(v) != v {
		return errors.New("a font family is one name without commas or quotes")
	}
	return nil
}

func checkTrimmed(v string) error {
	if strings.TrimSpace(v) != v {
		return errors.New("leading or trailing spaces")
	}
	return nil
}

func customAccent(a AccentChoice) bool {
	_, ok := a.Custom()
	return ok && strings.ToLower(string(a)) == string(a)
}

// deviceSettingList lists the settings of this device, kept in Preferences.
// Fields Preferences keeps only to migrate older files have no setting.
func deviceSettingList() []Setting {
	return sortSettings([]Setting{
		enumKey("appearance.style", func(p *devPrefs) *AppearanceMode { return &p.Appearance }, nil,
			ch("system", AppearanceSystem), ch("light", AppearanceLight), ch("dark", AppearanceDark)),
		stringKey("appearance.light_scheme", func(p *devPrefs) *string { return &p.LightScheme }, checkTrimmed),
		stringKey("appearance.dark_scheme", func(p *devPrefs) *string { return &p.DarkScheme }, checkTrimmed),
		enumKey("appearance.contrast", func(p *devPrefs) *Contrast { return &p.Contrast }, nil,
			ch("standard", ContrastStandard), ch("soft", ContrastSoft), ch("hard", ContrastHard)),
		enumKey("appearance.accent", func(p *devPrefs) *AccentChoice { return &p.Accent }, customAccent,
			ch("default", AccentDefault), ch("system", AccentSystem), ch("blue", AccentBlue),
			ch("lavender", AccentLavender), ch("mauve", AccentMauve), ch("pink", AccentPink),
			ch("red", AccentRed), ch("peach", AccentPeach), ch("yellow", AccentYellow),
			ch("green", AccentGreen), ch("teal", AccentTeal)),
		stringKey("appearance.language", func(p *devPrefs) *string { return &p.Language }, checkTrimmed),
		rangeKey("appearance.interface_scale", func(p *devPrefs) *int { return &p.InterfaceScale }, MinInterfaceScale, MaxInterfaceScale, InterfaceScaleStep),
		stringKey("fonts.interface", func(p *devPrefs) *string { return &p.FontFamily }, checkFontFamily),
		stringKey("fonts.chat", func(p *devPrefs) *string { return &p.ChatFontFamily }, checkFontFamily),
		stringKey("fonts.monospace", func(p *devPrefs) *string { return &p.MonoFontFamily }, checkFontFamily),

		rangeKey("chat.text_scale", func(p *devPrefs) *int { return &p.ChatTextScale }, MinChatTextScale, MaxChatTextScale, ChatTextScaleStep),
		rangeKey("chat.image_scale", func(p *devPrefs) *int { return &p.ChatImageScale }, MinChatImageScale, MaxChatImageScale, ChatImageScaleStep),
		rangeKey("chat.message_group_gap", func(p *devPrefs) *int { return &p.ChatMessageGroupGap }, MinChatMessageGroupGap, MaxChatMessageGroupGap, ChatMessageGroupGapStep),
		enumKey("chat.send_key", func(p *devPrefs) *SendKeyMode { return &p.SendKey }, nil,
			ch("enter", SendKeyEnter), ch("shift_enter", SendKeyShiftEnter), ch("ctrl_enter", SendKeyCtrlEnter)),
		enumKey("chat.public_room_search", func(p *devPrefs) *PublicRoomSearchMode { return &p.PublicRoomSearch }, nil,
			ch("server", PublicRoomSearchServer), ch("local", PublicRoomSearchLocal)),
		notKey("chat.name_disambiguation", func(p *devPrefs) *bool { return &p.NoNameDisambiguation }),
		boolKey("chat.auto_spacing", func(p *devPrefs) *bool { return &p.AutoSpacing }),
		notKey("chat.join_leaves", func(p *devPrefs) *bool { return &p.HideJoinLeaves }),
		notKey("chat.deleted_messages", func(p *devPrefs) *bool { return &p.HideDeletedMessages }),

		rangeKey("storage.media_cache_mb", func(p *devPrefs) *int { return &p.MediaCacheMB }, 128, 8192, 1, MediaCacheUnlimited),
		rangeKey("storage.media_cache_max_age_days", func(p *devPrefs) *int { return &p.MediaCacheMaxAgeDays }, MinMediaCacheMaxAgeDays, MaxMediaCacheMaxAgeDays, 1, MediaCacheAgeUnlimited),
		rangeKey("storage.history_max_age_days", func(p *devPrefs) *int { return &p.HistoryMaxAgeDays }, MinHistoryMaxAgeDays, MaxHistoryMaxAgeDays, 1, HistoryAgeUnlimited),
		boolKey("storage.keep_sent_media", func(p *devPrefs) *bool { return &p.KeepSentMedia }),

		jsonKey("network.proxy", func(p *devPrefs) *ProxyPrefs { return &p.Proxy }, ProxyPrefs.Validate, fixed),

		stringKey("calls.camera_device", func(p *devPrefs) *string { return &p.Calls.CameraDevice }, nil, fixed),
		allowedKey("calls.camera_height", func(p *devPrefs) *int { return &p.Calls.CameraHeight }, []int{360, 540, 720, 1080, 1440, 2160}),
		allowedKey("calls.camera_fps", func(p *devPrefs) *int { return &p.Calls.CameraFPS }, []int{15, 24, 30, 60}),
		allowedKey("calls.screen_height", func(p *devPrefs) *int { return &p.Calls.ScreenHeight }, []int{720, 1080, 1440, 2160, 0}),
		allowedKey("calls.screen_fps", func(p *devPrefs) *int { return &p.Calls.ScreenFPS }, []int{5, 10, 15, 24, 30, 60}),
		boolKey("calls.screen_audio", func(p *devPrefs) *bool { return &p.Calls.ScreenAudio }),
		stringKey("calls.input_device", func(p *devPrefs) *string { return &p.Calls.InputDevice }, nil, fixed),
		stringKey("calls.output_device", func(p *devPrefs) *string { return &p.Calls.OutputDevice }, nil, fixed),
		notKey("calls.echo_cancellation", func(p *devPrefs) *bool { return &p.Calls.NoEchoCancellation }),
		notKey("calls.noise_suppression", func(p *devPrefs) *bool { return &p.Calls.NoNoiseSuppression }),
		notKey("calls.auto_gain", func(p *devPrefs) *bool { return &p.Calls.NoAutoGain }),
		notKey("calls.peer_levelling", func(p *devPrefs) *bool { return &p.Calls.NoPeerLevelling }),
		boolKey("calls.push_to_talk", func(p *devPrefs) *bool { return &p.Calls.PushToTalk }),
		stringKey("calls.push_to_talk_key", func(p *devPrefs) *string { return &p.Calls.PushToTalkKey }, nil),
		notKey("calls.ringtone", func(p *devPrefs) *bool { return &p.Calls.SilentRingtone }),
		notKey("calls.cues", func(p *devPrefs) *bool { return &p.Calls.SilentCallCues }),

		stringKey("notifications.push_distributor", func(p *devPrefs) *string { return &p.PushDistributor }, checkTrimmed, fixed),

		boolKey("translation.enabled", func(p *devPrefs) *bool { return &p.Translation.Enabled }),
		enumKey("translation.display", func(p *devPrefs) *TranslationDisplayMode { return &p.Translation.DisplayMode }, nil,
			ch("replace", TranslationDisplayReplace), ch("bilingual", TranslationDisplayBilingual)),
		stringKey("translation.default_provider", func(p *devPrefs) *string { return &p.Translation.DefaultProvider }, nil, fixed),
		stringKey("translation.target_language", func(p *devPrefs) *string { return &p.Translation.TargetLanguage }, checkTrimmed),
		jsonKey("translation.providers", func(p *devPrefs) *[]TranslationProviderPrefs { return &p.Translation.Providers }, func(v []TranslationProviderPrefs) error {
			return TranslationPrefs{Providers: v}.Validate()
		}, fixed),
		boolKey("translation.cache", func(p *devPrefs) *bool { return &p.Translation.CacheEnabled }),
		rangeKey("translation.cache_retention_seconds", func(p *devPrefs) *int { return &p.Translation.CacheRetentionSeconds }, 0, 1<<31-1, 1),

		boolKey("transcription.enabled", func(p *devPrefs) *bool { return &p.Transcription.Enabled }),
		stringKey("transcription.language", func(p *devPrefs) *string { return &p.Transcription.Language }, checkTrimmed),
		boolKey("transcription.attach_on_send", func(p *devPrefs) *bool { return &p.Transcription.AttachOnSend }),
		boolKey("transcription.cache", func(p *devPrefs) *bool { return &p.Transcription.CacheEnabled }),
		rangeKey("transcription.cache_retention_seconds", func(p *devPrefs) *int { return &p.Transcription.CacheRetentionSeconds }, 0, 1<<31-1, 1),

		notKey("updates.check", func(p *devPrefs) *bool { return &p.NoUpdateChecks }),
		notKey("privacy.redact_reports", func(p *devPrefs) *bool { return &p.KeepIdentifiersInReports }),
		notKey("accounts.background_unread_badge", func(p *devPrefs) *bool { return &p.HideBackgroundAccountUnreadBadge }),

		boolKey("developer.enabled", func(p *devPrefs) *bool { return &p.DeveloperMode }),
		boolKey("developer.properties", func(p *devPrefs) *bool { return &p.ShowProperties }),
		enumKey("developer.log_level", func(p *devPrefs) *string { return &p.LogLevel }, nil,
			ch("info", ""), ch("trace", "trace"), ch("debug", "debug"), ch("warn", "warn"), ch("error", "error")),
		rangeKey("developer.memory.cache_mb", func(p *devPrefs) *int { return &p.MemoryCacheMB }, MinMemoryCacheMB, MaxMemoryCacheMB, 1),
		rangeKey("developer.memory.cache_items", func(p *devPrefs) *int { return &p.MemoryCacheItems }, MinMemoryCacheItems, MaxMemoryCacheItems, 1),
		boolKey("developer.memory.limit", func(p *devPrefs) *bool { return &p.MemoryLimitEnabled }),
		rangeKey("developer.memory.limit_mb", func(p *devPrefs) *int { return &p.MemoryLimitMB }, MinMemoryLimitMB, MaxMemoryLimitMB, 1),
		notKey("developer.memory.idle_reclaim", func(p *devPrefs) *bool { return &p.NoIdleReclaim }),

		intKey("state.window.width", func(p *devPrefs) *int { return &p.WindowWidth }, state),
		intKey("state.window.height", func(p *devPrefs) *int { return &p.WindowHeight }, state),
		intKey("state.window.x", func(p *devPrefs) *int { return &p.WindowX }, state),
		intKey("state.window.y", func(p *devPrefs) *int { return &p.WindowY }, state),
		boolKey("state.window.placed", func(p *devPrefs) *bool { return &p.WindowPlaced }, state),
		boolKey("state.window.maximized", func(p *devPrefs) *bool { return &p.WindowMaximized }, state),
		intKey("state.sidebar.left_width", func(p *devPrefs) *int { return &p.LeftSidebarWidth }, state),
		intKey("state.sidebar.right_width", func(p *devPrefs) *int { return &p.RightSidebarWidth }, state),
		boolKey("state.sidebar.space_rail_collapsed", func(p *devPrefs) *bool { return &p.SpaceRailCollapsed }, state),
		boolKey("state.composer.markdown_mode", func(p *devPrefs) *bool { return &p.ComposerMarkdownMode }, state),
		boolKey("state.sidebar.show_members", func(p *devPrefs) *bool { return &p.ShowMembers }, state),
		stringKey("state.shown_language", func(p *devPrefs) *string { return &p.ShownLanguage }, checkTrimmed, state),
		stringKey("state.last_homeserver", func(p *devPrefs) *string { return &p.LastHomeserver }, nil, state),
		stringsKey("state.room_header_actions", func(p *devPrefs) *[]string { return &p.RoomHeaderActions }, state),
		stringKey("state.emoji.last_category", func(p *devPrefs) *string { return &p.LastEmojiCategory }, nil, state),
		stringKey("state.emoji.last_tab", func(p *devPrefs) *string { return &p.LastPickerTab }, nil, state),
		intKey("state.emoji.skin_tone", func(p *devPrefs) *int { return &p.EmojiSkinTone }, state),
		intKey("state.keyboard.height_portrait", func(p *devPrefs) *int { return &p.KeyboardHeightPortrait }, state),
		intKey("state.keyboard.height_landscape", func(p *devPrefs) *int { return &p.KeyboardHeightLandscape }, state),
		entryMapKey("state.call_peers", func(p *devPrefs) *map[string]PeerAudio { return &p.CallPeers }, nil, state),
		boolKey("state.update_channel_set", func(p *devPrefs) *bool { return &p.UpdateChannelSet }, state),
	})
}

// accountSettingList lists the settings of one account, kept in
// AccountPreferences.
func accountSettingList() []Setting {
	return sortSettings([]Setting{
		enumKey("presence.mode", func(p *accPrefs) *PresenceMode { return &p.PresenceMode }, nil,
			ch("automatic", PresenceAutomatic), ch("online", PresenceOnline), ch("away", PresenceAway), ch("offline", PresenceOffline)),
		allowedKey("presence.auto_away_minutes", func(p *accPrefs) *int { return &p.AutoAwayMinutes }, AutoAwayChoices),

		boolKey("privacy.private_read_receipts", func(p *accPrefs) *bool { return &p.PrivateReadReceipts }),
		notKey("privacy.typing_notifications", func(p *accPrefs) *bool { return &p.DisableTypingNotifications }),
		notKey("privacy.url_previews", func(p *accPrefs) *bool { return &p.DisableURLPreviews }),
		boolKey("privacy.url_previews_in_encrypted", func(p *accPrefs) *bool { return &p.URLPreviewsInEncrypted }),
		enumKey("privacy.ignored_messages", func(p *accPrefs) *IgnoredMessageMode { return &p.IgnoredMessages }, nil,
			ch("hide", IgnoredMessagesHide), ch("placeholder", IgnoredMessagesPlaceholder), ch("sender", IgnoredMessagesWithSender)),
		boolKey("security.never_send_to_unverified", func(p *accPrefs) *bool { return &p.NeverSendToUnverifiedDevices }),

		enumKey("direct_calls.policy", func(p *accPrefs) *DirectCallPolicy { return &p.DirectCalls.Policy }, nil,
			ch("direct_chats", DirectCallDirectChats), ch("off", DirectCallOff), ch("all", DirectCallAllRooms)),
		boolKey("direct_calls.prefer_direct", func(p *accPrefs) *bool { return &p.DirectCalls.PreferDirect }),
		boolKey("direct_calls.allow_alongside", func(p *accPrefs) *bool { return &p.DirectCalls.AllowAlongside }),
		boolKey("direct_calls.relay_only", func(p *accPrefs) *bool { return &p.DirectCalls.RelayOnly }),

		boolKey("notifications.enabled", func(p *accPrefs) *bool { return &p.Notifications.Enabled }),
		boolKey("notifications.show_content", func(p *accPrefs) *bool { return &p.Notifications.ShowContent }),
		boolKey("notifications.sound", func(p *accPrefs) *bool { return &p.Notifications.Sound }),
		entryMapKey("notifications.rooms", func(p *accPrefs) *map[string]RoomNotifyOverride { return &p.Notifications.Rooms }, checkRoomNotifyOverride, fixed),
		entryMapKey("translation.rooms", func(p *accPrefs) *map[string]RoomTranslationPrefs { return &p.TranslationRooms }, nil, fixed),

		boolKey("sidebar.home_hides_space_rooms", func(p *accPrefs) *bool { return &p.HomeHideSpaceRooms }, fixed),
		enumKey("sidebar.sort", func(p *accPrefs) *RoomSort { return &p.RoomSort }, nil,
			ch("activity", RoomSortActivity), ch("unread_first", RoomSortUnreadFirst), ch("name", RoomSortName), ch("space", RoomSortSpace)).fixed(),
		boolKey("sidebar.filter.unread_only", func(p *accPrefs) *bool { return &p.RoomFilter.UnreadOnly }, fixed),
		boolKey("sidebar.filter.mentions_only", func(p *accPrefs) *bool { return &p.RoomFilter.MentionsOnly }, fixed),
		boolKey("sidebar.filter.hide_muted", func(p *accPrefs) *bool { return &p.RoomFilter.HideMuted }, fixed),
		enumKey("sidebar.filter.kind", func(p *accPrefs) *RoomKind { return &p.RoomFilter.Kind }, nil,
			ch("all", RoomKindAll), ch("direct", RoomKindDirect), ch("group", RoomKindGroup)).fixed(),
		stringsKey("directory.servers", func(p *accPrefs) *[]string { return &p.DirectoryServers }, fixed),
		jsonKey("stickers.hidden_packs", func(p *accPrefs) *[]HiddenStickerPack { return &p.HiddenStickerPacks }, nil, fixed),

		stringsKey("state.sidebar.filter_order", func(p *accPrefs) *[]string { return &p.RoomFilterOrder }, state),
		entryMapKey("state.sidebar.sections", func(p *accPrefs) *map[string]SpaceSectionPrefs { return &p.SpaceSections }, nil, state),
		entryMapKey("state.search.public_rooms", func(p *accPrefs) *map[string]RoomSearchOverride { return &p.PublicRoomSearchRooms }, checkRoomSearchOverride, state),
		stringKey("state.push_endpoint", func(p *accPrefs) *string { return &p.PushEndpoint }, nil, state),
		stringKey("state.push_receipt", func(p *accPrefs) *string { return &p.PushReceipt }, nil, state),
		stringKey("state.last_space", func(p *accPrefs) *string { return &p.LastSpace }, nil, state),
		stringKey("state.directory.last_server", func(p *accPrefs) *string { return &p.LastDirectoryServer }, nil, state),
		stringKey("state.stickers.last_pack", func(p *accPrefs) *string { return &p.LastStickerPack }, nil, state),
		stringKey("state.stickers.last_inline_pack", func(p *accPrefs) *string { return &p.LastInlinePack }, nil, state),
		jsonKey("state.recent.stickers", func(p *accPrefs) *[]RecentCustomItem { return &p.RecentStickers }, nil, state),
		jsonKey("state.recent.inline_emoji", func(p *accPrefs) *[]RecentCustomItem { return &p.RecentInlineEmoji }, nil, state),
		stringsKey("state.recent.reactions", func(p *accPrefs) *[]string { return &p.RecentReactions }, state),
	})
}

func checkRoomNotifyOverride(roomID string, v RoomNotifyOverride) error {
	if roomID == "" {
		return errors.New("empty room ID")
	}
	switch v {
	case RoomNotifyFollow, RoomNotifyMentions, RoomNotifyOff:
		return nil
	default:
		return errors.New("a room takes \"mentions\" or \"off\"")
	}
}

func checkRoomSearchOverride(roomID string, v RoomSearchOverride) error {
	if roomID == "" {
		return errors.New("empty room ID")
	}
	switch v {
	case RoomSearchDefault, RoomSearchServer, RoomSearchLocal:
		return nil
	default:
		return errors.New("a room takes \"server\" or \"local\"")
	}
}
