// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"encoding/json/jsontext"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// legacyFields are the Preferences fields kept only to migrate older
// preferences.json files; they have no setting.
var legacyFields = map[string]bool{
	"Theme": true, "ColorScheme": true,
	"LastSpace": true, "HomeHideSpaceRooms": true, "RoomSort": true, "RoomFilter": true,
	"RoomsCollapsed": true, "LowPriorityCollapsed": true, "LeftRoomsExpanded": true, "NotJoinedExpanded": true,
	"CollapsedSubSpaces": true, "CollapsedTags": true,
	"LastStickerPack": true, "LastInlinePack": true, "HiddenStickerPacks": true,
	"RecentStickers": true, "RecentInlineEmoji": true, "RecentReactions": true,
	"DirectoryServers": true, "LastDirectoryServer": true, "Notifications": true,
	"Translation.Rooms": true,
	"PresenceMode":      true, "AutoAwayMinutes": true, "PrivateReadReceipts": true,
	"DisableTypingNotifications": true, "DisableURLPreviews": true, "URLPreviewsInEncrypted": true,
	"NeverSendToUnverifiedDevices": true,
}

// uncoveredFields lists the leaf fields of v that no setting keeps.
func uncoveredFields(v reflect.Value, settings []Setting, target any, skip map[string]bool) []string {
	covered := func(fv reflect.Value) bool {
		for _, s := range settings {
			p := reflect.ValueOf(s.addr(target))
			if p.Pointer() == fv.Addr().Pointer() && p.Elem().Type() == fv.Type() {
				return true
			}
		}
		return false
	}
	var missing []string
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		t := v.Type()
		for i := range t.NumField() {
			name := t.Field(i).Name
			if path != "" {
				name = path + "." + name
			}
			fv := v.Field(i)
			switch {
			case skip[name] || covered(fv):
			case fv.Kind() == reflect.Struct:
				walk(fv, name)
			default:
				missing = append(missing, name)
			}
		}
	}
	walk(v, "")
	return missing
}

func TestEverySettingFieldHasAKey(t *testing.T) {
	p := DefaultPreferences()
	if missing := uncoveredFields(reflect.ValueOf(&p).Elem(), SettingsIn(ScopeDevice), &p, legacyFields); len(missing) > 0 {
		t.Errorf("Preferences fields without a setting: %v", missing)
	}
	ap := DefaultAccountPreferences()
	if missing := uncoveredFields(reflect.ValueOf(&ap).Elem(), SettingsIn(ScopeAccount), &ap, nil); len(missing) > 0 {
		t.Errorf("AccountPreferences fields without a setting: %v", missing)
	}
}

func TestSettingDefaultsAreValid(t *testing.T) {
	for _, s := range Settings() {
		if err := s.Validate(s.Default()); err != nil {
			t.Errorf("%s: default %s does not validate: %v", s.Key, s.Default(), err)
		}
		if s.Kind == SettingEnum && len(s.Choices) == 0 {
			t.Errorf("%s: enum without choices", s.Key)
		}
		for _, part := range KeyParts(s.Key) {
			if part == "" || strings.ToLower(part) != part || strings.ContainsAny(part, " -") {
				t.Errorf("%s: key parts are lower snake case", s.Key)
			}
		}
		if s.State && !strings.HasPrefix(s.Key, "state.") || !s.State && strings.HasPrefix(s.Key, "state.") {
			t.Errorf("%s: state keys and only those start with state.", s.Key)
		}
	}
}

func TestLookupSetting(t *testing.T) {
	s, ok := LookupSetting("chat.text_scale")
	if !ok || s.Kind != SettingInt || s.Scope != ScopeDevice || !s.HasRange || s.Min != MinChatTextScale || s.Step != ChatTextScaleStep {
		t.Fatalf("chat.text_scale = %+v, %v", s, ok)
	}
	s, ok = LookupSetting("presence.mode")
	if !ok || s.Scope != ScopeAccount || s.Kind != SettingEnum {
		t.Fatalf("presence.mode = %+v, %v", s, ok)
	}
	if _, ok := LookupSetting("chat"); ok {
		t.Fatal("a group is not a setting")
	}
}

func errKind(err error) SettingErrorKind {
	var se *SettingError
	if errors.As(err, &se) {
		return se.Kind
	}
	return 0
}

func TestSettingValidate(t *testing.T) {
	for _, tc := range []struct {
		key, raw string
		want     SettingErrorKind
	}{
		{"chat.text_scale", `100`, 0},
		{"chat.text_scale", `101`, SettingOffStep},
		{"chat.text_scale", `200`, SettingOutOfRange},
		{"chat.text_scale", `"100"`, SettingWrongType},
		{"storage.media_cache_mb", `-1`, 0},
		{"storage.media_cache_mb", `-2`, SettingOutOfRange},
		{"appearance.style", `"dark"`, 0},
		{"appearance.style", `""`, SettingUnknownChoice},
		{"appearance.accent", `"#1e66f5"`, 0},
		{"appearance.accent", `"#1E66F5"`, SettingUnknownChoice},
		{"appearance.accent", `"purple"`, SettingUnknownChoice},
		{"fonts.chat", `"Inter, Noto"`, SettingInvalid},
		{"presence.auto_away_minutes", `10`, 0},
		{"presence.auto_away_minutes", `7`, SettingUnknownChoice},
		{"network.proxy", `{"mode":"manual","scheme":"socks5","host":"127.0.0.1","port":1080}`, 0},
		{"network.proxy", `{"mode":"manual"}`, SettingInvalid},
		{"network.proxy", `{"mode":"off","hots":"x"}`, SettingWrongType},
		{"notifications.rooms", `{"!a:b":"off"}`, 0},
		{"notifications.rooms", `{"!a:b":"loud"}`, SettingInvalid},
		{"directory.servers", `["example.org"]`, 0},
		{"directory.servers", `"example.org"`, SettingWrongType},
	} {
		s, ok := LookupSetting(tc.key)
		if !ok {
			t.Fatalf("no setting %s", tc.key)
		}
		err := s.Validate(jsontext.Value(tc.raw))
		if got := errKind(err); got != tc.want || (tc.want == 0) != (err == nil) {
			t.Errorf("%s = %s: error %v, want kind %d", tc.key, tc.raw, err, tc.want)
		}
	}
}

func TestSettingNamesForFields(t *testing.T) {
	p := DefaultPreferences()
	p.NoUpdateChecks = true
	p.LogLevel = "info"
	p.SendKey = SendKeyShiftEnter
	for key, want := range map[string]string{
		"updates.check":            `false`,
		"developer.log_level":      `"info"`,
		"chat.send_key":            `"shift_enter"`,
		"appearance.style":         `"system"`,
		"chat.name_disambiguation": `true`,
		"directory.servers":        ``,
	} {
		s, _ := LookupSetting(key)
		if s.Scope == ScopeAccount {
			ap := DefaultAccountPreferences()
			if got := string(s.Value(&ap)); got != `[]` {
				t.Errorf("%s = %s, want []", key, got)
			}
			continue
		}
		if got := string(s.Value(&p)); got != want {
			t.Errorf("%s = %s, want %s", key, got, want)
		}
	}
	s, _ := LookupSetting("updates.check")
	if err := s.Set(&p, jsontext.Value(`true`)); err != nil || p.NoUpdateChecks {
		t.Fatalf("set updates.check true: %v, NoUpdateChecks %v", err, p.NoUpdateChecks)
	}
	s, _ = LookupSetting("developer.log_level")
	if err := s.Set(&p, jsontext.Value(`"info"`)); err != nil || p.LogLevel != "" {
		t.Fatalf("set log level info: %v, %q", err, p.LogLevel)
	}
	if !SameValue(jsontext.Value(`{"a": 1, "b":[2]}`), jsontext.Value(`{"b":[2],"a":1}`)) {
		t.Fatal("SameValue ignores member order and spacing")
	}
}
