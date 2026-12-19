// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
	for _, got := range []AccountPreferences{DefaultAccountPreferences(), mustReadLegacyAccount(t, ""), mustReadLegacyAccount(t, t.TempDir())} {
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

func TestAccountPreferencesNormalize(t *testing.T) {
	p := ExtractAccountPreferences(legacyAccountPrefsFixture())
	p.PresenceMode = "invalid"
	p.AutoAwayMinutes = 99
	p.RoomSort = "invalid"
	p.RoomFilter.Kind = "invalid"
	p.DirectCalls = DirectCallPrefs{Policy: "invalid", PreferDirect: true, AllowAlongside: true, RelayOnly: true}
	p.TranslationRooms = map[string]RoomTranslationPrefs{"": {AutoTranslate: true}, "empty": {TargetLanguage: " "}, "auto": {AutoTranslate: true}, "room": {SourceLanguage: " en ", TargetLanguage: " fr ", SendTargetLanguage: " de "}}
	dir := t.TempDir()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, accountPrefsFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got := mustReadLegacyAccount(t, dir)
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
}

func TestOpenAccountPrefsStoreMovesLegacyPreferences(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t, t.TempDir())
	legacy := legacyAccountPrefsFixture()
	want := ExtractAccountPreferences(legacy)
	calls := 0
	from := func() (AccountPreferences, error) {
		calls++
		return want, nil
	}
	wantScalars := want.Clone()
	wantScalars.Notifications.Rooms = nil
	wantScalars.TranslationRooms = nil
	wantScalars.SpaceSections = nil
	for range 2 {
		s, err := OpenAccountPrefsStore(ctx, db, "acc1", from, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Get(); !reflect.DeepEqual(got, wantScalars) {
			t.Fatalf("got %+v, want %+v", got, wantScalars)
		}
		if !reflect.DeepEqual(s.RoomNotifyOverrides(), want.Notifications.Rooms) ||
			!reflect.DeepEqual(s.TranslationRooms(), want.TranslationRooms) ||
			!reflect.DeepEqual(s.SpaceSection("space"), want.SpaceSection("space")) {
			t.Fatalf("entry maps mismatch: notify=%v trans=%v space=%+v", s.RoomNotifyOverrides(), s.TranslationRooms(), s.SpaceSection("space"))
		}
	}
	if calls != 1 {
		t.Fatalf("legacy preferences read %d times, want once", calls)
	}
	other, err := OpenAccountPrefsStore(ctx, db, "acc2", nil, nil)
	if err != nil || !reflect.DeepEqual(other.Get(), DefaultAccountPreferences()) {
		t.Fatalf("a new account starts at defaults: %+v, %v", other.Get(), err)
	}
	if err := db.DeleteScope(ctx, "acc1"); err != nil {
		t.Fatal(err)
	}
	if rows, _ := db.Rows(ctx, "acc1"); len(rows) != 0 {
		t.Fatalf("rows left after DeleteScope: %v", rows)
	}
	if entries, _ := db.Entries(ctx, "acc1"); len(entries) != 0 {
		t.Fatalf("entries left after DeleteScope: %v", entries)
	}
}

func TestAccountPrefsStore(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	s := NewAccountPrefsStore(db, "acc", DefaultAccountPreferences())
	var updates []AccountPreferences
	stop := s.Subscribe(func(p AccountPreferences) { updates = append(updates, p) })
	s.SetRoomNotifyOverride("mentions", RoomNotifyMentions)
	s.SetRoomNotifyOverride("off", RoomNotifyOff)
	delete(s.RoomNotifyOverrides(), "off")
	if !s.AcceptsNotification("follow", false) || s.AcceptsNotification("mentions", false) || !s.AcceptsNotification("mentions", true) || s.AcceptsNotification("off", true) {
		t.Fatal("unexpected room policy")
	}
	if s.SetNotificationsEnabled(true) || len(updates) != 0 {
		t.Fatal("unchanged setting notified")
	}
	if !s.SetNotificationsEnabled(false) || len(updates) != 1 || updates[0].Notifications.Enabled {
		t.Fatal("missing notification change")
	}
	stop()
	s.Update(func(p *AccountPreferences) { p.LastSpace = "latest" })
	s.Flush()
	got, err := OpenAccountPrefsStore(context.Background(), db, "acc", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := got.Get(); len(updates) != 1 || p.LastSpace != "latest" || p.Notifications.Enabled || got.RoomNotifyOverride("off") != RoomNotifyOff {
		t.Fatalf("unsubscribe or flush failed: %+v, off=%q", p, got.RoomNotifyOverride("off"))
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
