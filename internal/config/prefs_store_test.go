// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAcceptsNotification(t *testing.T) {
	tests := []struct {
		override  RoomNotifyOverride
		highlight bool
		want      bool
	}{
		{RoomNotifyFollow, false, true},
		{RoomNotifyFollow, true, true},
		{RoomNotifyMentions, false, false},
		{RoomNotifyMentions, true, true},
		{RoomNotifyOff, false, false},
		{RoomNotifyOff, true, false},
	}
	for _, tt := range tests {
		if got := AcceptsNotification(tt.override, tt.highlight); got != tt.want {
			t.Errorf("AcceptsNotification(%q, %v) = %v, want %v", tt.override, tt.highlight, got, tt.want)
		}
	}
}

func TestPrefsStorePersistenceAndSubscriptions(t *testing.T) {
	dir := t.TempDir()
	ps := NewPrefsStore(dir, DefaultPreferences())

	var observed []string
	unsub := ps.Subscribe(func(p Preferences) {
		observed = append(observed, p.DarkScheme)
	})

	ps.Update(func(p *Preferences) {
		p.WindowWidth = 1400
	})
	ps.Save(func(p *Preferences) {
		p.Appearance = AppearanceLight
		p.DarkScheme = "nord"
		p.Accent = AccentMauve
		p.Notifications.Rooms = map[string]RoomNotifyOverride{
			"!muted:example.org":    RoomNotifyOff,
			"!mentions:example.org": RoomNotifyMentions,
		}
	})
	unsub()
	ps.Save(func(p *Preferences) {
		p.Language = "zh-Hans"
	})
	ps.Flush()

	if len(observed) != 2 || observed[1] != "nord" {
		t.Fatalf("observed schemes = %v, want [\"\" nord]", observed)
	}
	if ps.AcceptsNotification("!muted:example.org", true) {
		t.Fatal("expected RoomNotifyOff to reject highlights")
	}
	if ps.AcceptsNotification("!mentions:example.org", false) || !ps.AcceptsNotification("!mentions:example.org", true) {
		t.Fatal("expected RoomNotifyMentions to allow only highlights")
	}
	if !ps.AcceptsNotification("!other:example.org", false) {
		t.Fatal("expected default room to accept notifications")
	}

	if !ps.SetNotificationsEnabled(false) {
		t.Fatal("expected SetNotificationsEnabled(false) to report changed")
	}
	if ps.SetNotificationsEnabled(false) {
		t.Fatal("expected repeated SetNotificationsEnabled(false) to be a no-op")
	}
	ps.Flush()

	loaded := LoadPreferences(dir)
	if loaded.Appearance != AppearanceLight || loaded.DarkScheme != "nord" || loaded.Accent != AccentMauve || loaded.Language != "zh-Hans" || loaded.WindowWidth != 1400 || loaded.Notifications.Enabled {
		t.Fatalf("reloaded prefs mismatch: %+v", loaded)
	}
}

func TestPrefsStoreWriteKeepsNewestSnapshot(t *testing.T) {
	dir := t.TempDir()
	ps := NewPrefsStore(dir, DefaultPreferences())
	newer, older := DefaultPreferences(), DefaultPreferences()
	newer.WindowWidth, older.WindowWidth = 1500, 900

	ps.write(2, newer)
	ps.write(1, older)

	if got := LoadPreferences(dir).WindowWidth; got != 1500 {
		t.Fatalf("WindowWidth = %d, want 1500 from the newer snapshot", got)
	}
}

func TestLoadPreferencesShowProperties(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{}`, false},
		{`{"show_properties":true}`, true},
		{`{"show_message_properties":true}`, true},
		{`{"show_properties":false,"show_message_properties":true}`, false},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadPreferences(dir).ShowProperties; got != tc.want {
			t.Fatalf("%s: ShowProperties = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestLoadPreferencesLegacyThemeMigration(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want AppearanceMode
	}{
		{`{"theme":"latte"}`, AppearanceLight},
		{`{"theme":"mocha"}`, AppearanceDark},
		{`{}`, AppearanceSystem},
		{`{"theme":"latte","appearance":"dark","color_scheme":"gruvbox","accent":"teal"}`, AppearanceDark},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got := LoadPreferences(dir)
		if got.Appearance != tc.want {
			t.Errorf("%s: Appearance = %q, want %q", tc.raw, got.Appearance, tc.want)
		}
	}
}

func TestLoadPreferencesLegacyColorSchemeMigration(t *testing.T) {
	for _, tc := range []struct {
		raw         string
		dark, light string
		contrast    Contrast
	}{
		{`{"color_scheme":"gruvbox-hard"}`, "gruvbox-dark", "gruvbox-light", ContrastHard},
		{`{"color_scheme":"catppuccin-frappe"}`, "catppuccin-frappe", "catppuccin-latte", ContrastStandard},
		{`{"color_scheme":"gone"}`, "", "", ContrastStandard},
		{`{"color_scheme":"nord","dark_scheme":"dracula"}`, "dracula", "", ContrastStandard},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got := LoadPreferences(dir)
		if got.DarkScheme != tc.dark || got.LightScheme != tc.light || got.Contrast != tc.contrast || got.ColorScheme != "" {
			t.Errorf("%s: dark=%q light=%q contrast=%q legacy=%q", tc.raw, got.DarkScheme, got.LightScheme, got.Contrast, got.ColorScheme)
		}
	}
}

func TestLoadPreferencesCustomAccent(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want AccentChoice
	}{
		{`{"accent":"#e01b24"}`, CustomAccent(0xe01b24)},
		{`{"accent":"#e01b2"}`, AccentDefault},
		{`{"accent":"#zzzzzz"}`, AccentDefault},
		{`{"accent":"system"}`, AccentSystem},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadPreferences(dir).Accent; got != tc.want {
			t.Errorf("%s: Accent = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestLoadPreferencesDeveloperModeDefaultsOn(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{}`, true},
		{`{"developer_mode":false}`, false},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := LoadPreferences(dir).DeveloperMode; got != tc.want {
			t.Fatalf("%s: DeveloperMode = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
