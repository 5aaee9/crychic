// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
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
	db := openTestDB(t, t.TempDir())
	ps := NewPrefsStore(db, DefaultPreferences())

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
	})
	unsub()
	ps.Save(func(p *Preferences) {
		p.Language = "zh-Hans"
	})
	ps.Flush()

	if len(observed) != 2 || observed[1] != "nord" {
		t.Fatalf("observed schemes = %v, want [\"\" nord]", observed)
	}
	loaded := reopenPrefs(t, db)
	if loaded.Appearance != AppearanceLight || loaded.DarkScheme != "nord" || loaded.Accent != AccentMauve || loaded.Language != "zh-Hans" || loaded.WindowWidth != 1400 {
		t.Fatalf("reloaded prefs mismatch: %+v", loaded)
	}
	rows, err := db.Rows(context.Background(), GlobalScope)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 || string(rows["appearance.style"]) != `"light"` || string(rows["state.window.width"]) != `1400` {
		t.Fatalf("stored rows = %v, want only the five changed settings", rows)
	}
	ps.Save(func(p *Preferences) { p.Appearance = AppearanceSystem })
	ps.Flush()
	if rows, _ := db.Rows(context.Background(), GlobalScope); rows["appearance.style"] != nil {
		t.Fatalf("a setting back at its default stays stored: %v", rows)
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
		if got := mustReadLegacy(t, dir).ShowProperties; got != tc.want {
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
		got := mustReadLegacy(t, dir)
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
		got := mustReadLegacy(t, dir)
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
		if got := mustReadLegacy(t, dir).Accent; got != tc.want {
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
		if got := mustReadLegacy(t, dir).DeveloperMode; got != tc.want {
			t.Fatalf("%s: DeveloperMode = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
