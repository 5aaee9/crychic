// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func legacyAccountPrefsFixture() Preferences {
	return Preferences{
		LastSpace: "space", HomeHideSpaceRooms: true, RoomSort: RoomSortSpace, RoomFilter: RoomFilter{Kind: RoomKindGroup},
		RoomsCollapsed: true, LowPriorityCollapsed: true, LeftRoomsExpanded: true, NotJoinedExpanded: true,
		CollapsedSubSpaces: []string{"sub"}, CollapsedTags: []string{"tag"}, LastStickerPack: "pack", LastInlinePack: "inline",
		HiddenStickerPacks: []HiddenStickerPack{{RoomID: "hidden"}}, RecentStickers: []RecentCustomItem{{URL: "sticker"}}, RecentInlineEmoji: []RecentCustomItem{{URL: "emoji"}}, RecentReactions: []string{"yes"},
		DirectoryServers: []string{"server"}, LastDirectoryServer: "server",
		Notifications: NotificationPrefs{Sound: true, Rooms: map[string]RoomNotifyOverride{"room": RoomNotifyOff}},
		PresenceMode:  PresenceOffline, AutoAwayMinutes: 0, PrivateReadReceipts: true, DisableTypingNotifications: true, DisableURLPreviews: true, URLPreviewsInEncrypted: true, NeverSendToUnverifiedDevices: true,
		Translation:       TranslationPrefs{Rooms: map[string]RoomTranslationPrefs{"room": {SourceLanguage: " en ", TargetLanguage: "fr", SendTargetLanguage: "de"}}},
		RoomHeaderActions: []string{"search"},
	}
}

func mutateAccountCollections(p AccountPreferences) {
	sec := p.SpaceSections["space"]
	sec.CollapsedSubSpaces[0] = ""
	sec.CollapsedTags[0] = ""
	delete(p.SpaceSections, "space")
	p.HiddenStickerPacks[0].RoomID = ""
	p.RecentStickers[0].URL = ""
	p.RecentInlineEmoji[0].URL = ""
	p.RecentReactions[0] = ""
	p.DirectoryServers[0] = ""
	delete(p.Notifications.Rooms, "room")
	delete(p.TranslationRooms, "room")
}

func TestAccountPreferencesDefaultsAndClone(t *testing.T) {
	want := AccountPreferences{Notifications: NotificationPrefs{Enabled: true, ShowContent: true, Sound: true}, AutoAwayMinutes: 5, PresenceMode: PresenceAutomatic}
	for _, got := range []AccountPreferences{DefaultAccountPreferences(), LoadAccountPreferences(""), LoadAccountPreferences(t.TempDir())} {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("defaults: %+v", got)
		}
	}
	p := ExtractAccountPreferences(legacyAccountPrefsFixture())
	mutateAccountCollections(p.Clone())
	if !reflect.DeepEqual(p, ExtractAccountPreferences(legacyAccountPrefsFixture())) {
		t.Fatal("clone aliases original")
	}
	legacy := legacyAccountPrefsFixture()
	clone := legacy.Clone()
	clone.CollapsedTags[0] = ""
	clone.RoomHeaderActions[0] = ""
	if !reflect.DeepEqual(legacy, legacyAccountPrefsFixture()) {
		t.Fatal("legacy clone aliases original")
	}
}

func TestExtractAccountPreferences(t *testing.T) {
	legacy := legacyAccountPrefsFixture()
	got := ExtractAccountPreferences(legacy)
	want := AccountPreferences{
		LastSpace: "space", HomeHideSpaceRooms: true, RoomSort: RoomSortSpace, RoomFilter: RoomFilter{Kind: RoomKindGroup},
		SpaceSections: map[string]SpaceSectionPrefs{
			"space": {
				RoomsCollapsed: true, LowPriorityCollapsed: true, LeftRoomsExpanded: true, NotJoinedExpanded: true,
				CollapsedSubSpaces: []string{"sub"}, CollapsedTags: []string{"tag"},
			},
		},
		LastStickerPack: "pack", LastInlinePack: "inline",
		HiddenStickerPacks: []HiddenStickerPack{{RoomID: "hidden"}}, RecentStickers: []RecentCustomItem{{URL: "sticker"}}, RecentInlineEmoji: []RecentCustomItem{{URL: "emoji"}}, RecentReactions: []string{"yes"},
		DirectoryServers: []string{"server"}, LastDirectoryServer: "server",
		Notifications: NotificationPrefs{Sound: true, Rooms: map[string]RoomNotifyOverride{"room": RoomNotifyOff}},
		PresenceMode:  PresenceOffline, AutoAwayMinutes: 0, PrivateReadReceipts: true, DisableTypingNotifications: true, DisableURLPreviews: true, URLPreviewsInEncrypted: true, NeverSendToUnverifiedDevices: true,
		TranslationRooms: map[string]RoomTranslationPrefs{"room": {SourceLanguage: "en", TargetLanguage: "fr", SendTargetLanguage: "de"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extracted: %+v", got)
	}
	mutateAccountCollections(got)
	if !reflect.DeepEqual(legacy, legacyAccountPrefsFixture()) {
		t.Fatal("extraction modified legacy preferences")
	}
}

func TestAccountPreferencesRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "account")
	p := ExtractAccountPreferences(legacyAccountPrefsFixture())
	roundTrip := func() AccountPreferences {
		t.Helper()
		if err := SaveAccountPreferences(dir, p); err != nil {
			t.Fatal(err)
		}
		return LoadAccountPreferences(dir)
	}
	if got := roundTrip(); !reflect.DeepEqual(got, p) {
		t.Fatalf("round trip: %+v", got)
	}
	p.PresenceMode = "invalid"
	p.AutoAwayMinutes = 99
	p.RoomSort = "invalid"
	p.RoomFilter.Kind = "invalid"
	p.DirectCalls = DirectCallPrefs{Policy: "invalid", PreferDirect: true, AllowAlongside: true, RelayOnly: true}
	p.TranslationRooms = map[string]RoomTranslationPrefs{"": {AutoTranslate: true}, "empty": {TargetLanguage: " "}, "auto": {AutoTranslate: true}, "room": {SourceLanguage: " en ", TargetLanguage: " fr ", SendTargetLanguage: " de "}}
	got := roundTrip()
	want := map[string]RoomTranslationPrefs{"auto": {AutoTranslate: true}, "room": {SourceLanguage: "en", TargetLanguage: "fr", SendTargetLanguage: "de"}}
	if got.PresenceMode != PresenceAutomatic || got.AutoAwayMinutes != 5 || got.RoomSort != RoomSortActivity || got.RoomFilter.Kind != RoomKindAll ||
		got.DirectCalls.Policy != DirectCallDirectChats || !got.DirectCalls.PreferDirect || !got.DirectCalls.AllowAlongside || !got.DirectCalls.RelayOnly ||
		!reflect.DeepEqual(got.TranslationRooms, want) {
		t.Fatalf("normalized: %+v", got)
	}
	if (DirectCallPrefs{Policy: DirectCallOff}).AllowsRoom(true) ||
		!(DirectCallPrefs{Policy: DirectCallDirectChats}).AllowsRoom(true) ||
		(DirectCallPrefs{Policy: DirectCallDirectChats}).AllowsRoom(false) ||
		!(DirectCallPrefs{Policy: DirectCallAllRooms}).AllowsRoom(false) {
		t.Fatal("unexpected DirectCallPrefs.AllowsRoom")
	}
	delete(p.TranslationRooms, "auto")
	delete(p.TranslationRooms, "room")
	if roundTrip().TranslationRooms != nil {
		t.Fatal("empty map retained")
	}
}

func TestLoadOrMigrateAccountPreferences(t *testing.T) {
	dir := t.TempDir()
	legacy := legacyAccountPrefsFixture()
	want := ExtractAccountPreferences(legacy)
	for _, first := range []bool{true, false} {
		got, migrated, err := LoadOrMigrateAccountPreferences(dir, legacy)
		if err != nil || migrated != first || !reflect.DeepEqual(got, want) {
			t.Fatalf("first=%v migrated=%v err=%v got=%+v", first, migrated, err, got)
		}
		legacy.LastSpace = "changed"
	}
	if _, migrated, err := LoadOrMigrateAccountPreferences("", legacy); err != nil || migrated {
		t.Fatalf("empty path: %v %v", migrated, err)
	}
}

func TestAccountPrefsStore(t *testing.T) {
	dir := t.TempDir()
	s := NewAccountPrefsStore(dir, DefaultAccountPreferences())
	var updates []AccountPreferences
	stop := s.Subscribe(func(p AccountPreferences) { updates = append(updates, p) })
	s.Update(func(p *AccountPreferences) {
		p.Notifications.Rooms = map[string]RoomNotifyOverride{"mentions": RoomNotifyMentions, "off": RoomNotifyOff}
	})
	delete(s.Get().Notifications.Rooms, "off")
	if !s.AcceptsNotification("follow", false) || s.AcceptsNotification("mentions", false) || !s.AcceptsNotification("mentions", true) || s.AcceptsNotification("off", true) {
		t.Fatal("unexpected room policy")
	}
	if s.SetNotificationsEnabled(true) || len(updates) != 1 {
		t.Fatal("unchanged setting notified")
	}
	if _, err := os.Stat(filepath.Join(dir, accountPrefsFile)); !os.IsNotExist(err) {
		t.Fatalf("unexpected write: %v", err)
	}
	if !s.SetNotificationsEnabled(false) || len(updates) != 2 || updates[1].Notifications.Enabled {
		t.Fatal("missing notification change")
	}
	stop()
	waitFor := func(want AccountPreferences) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for !reflect.DeepEqual(LoadAccountPreferences(dir), want) {
			if time.Now().After(deadline) {
				t.Fatal("write timed out")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(s.Get())
	saved := s.Save(func(p *AccountPreferences) { p.LastSpace = "saved" })
	delete(saved.Notifications.Rooms, "off")
	waitFor(s.Get())
	s.Update(func(p *AccountPreferences) { p.LastSpace = "latest" })
	s.Flush()
	if len(updates) != 2 || LoadAccountPreferences(dir).LastSpace != "latest" {
		t.Fatal("unsubscribe or flush failed")
	}
}

func TestAccountPrefsStoreRejectsStaleWrite(t *testing.T) {
	dir := t.TempDir()
	s := NewAccountPrefsStore(dir, DefaultAccountPreferences())
	stale := s.Save(func(p *AccountPreferences) { p.LastSpace = "old" })
	s.Update(func(p *AccountPreferences) { p.LastSpace = "new" })
	s.Flush()
	s.write(1, stale)
	if got := LoadAccountPreferences(dir).LastSpace; got != "new" {
		t.Fatalf("stale write won: %q", got)
	}
}

func TestNilAccountPrefsStore(t *testing.T) {
	var s *AccountPrefsStore
	s.SetErrorHandler(nil)
	s.Subscribe(nil)()
	s.Flush()
	if !s.AcceptsNotification("room", false) || s.SetNotificationsEnabled(true) {
		t.Fatal("nil store notification policy")
	}
	for _, got := range []AccountPreferences{s.Get(), s.Update(nil), s.Save(nil)} {
		if !reflect.DeepEqual(got, DefaultAccountPreferences()) {
			t.Fatal("expected defaults")
		}
	}
}
