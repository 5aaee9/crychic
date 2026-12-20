// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	// Use v1 to generate preferences written by older releases.
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPresencePreferencesLoad(t *testing.T) {
	dir := t.TempDir()
	if got := mustReadLegacy(t, dir); got.PresenceMode != PresenceAutomatic || got.AutoAwayMinutes != 5 {
		t.Fatalf("defaults = %q, %d", got.PresenceMode, got.AutoAwayMinutes)
	}
	for _, tc := range []struct {
		raw     string
		mode    PresenceMode
		minutes int
	}{
		{`{"presence_mode":"away","auto_away_minutes":0}`, PresenceAway, 0},
		{`{"presence_mode":"busy","auto_away_minutes":7}`, PresenceAutomatic, 5},
	} {
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got := mustReadLegacy(t, dir)
		if got.PresenceMode != tc.mode || got.AutoAwayMinutes != tc.minutes {
			t.Errorf("%s: got %q, %d", tc.raw, got.PresenceMode, got.AutoAwayMinutes)
		}
	}
}

func TestLanguagePreferenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	prefs := DefaultPreferences()
	if prefs.Language != "" {
		t.Fatalf("default Language = %q, want empty", prefs.Language)
	}

	prefs.Language = "zh-Hans"
	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	loaded := mustReadLegacy(t, dir)
	if loaded.Language != "zh-Hans" {
		t.Fatalf("loaded Language = %q, want zh-Hans", loaded.Language)
	}

	// Whitespace around a manually edited tag is trimmed on load.
	raw := []byte(`{"theme":"mocha","language":"  en  "}`)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatalf("write raw prefs: %v", err)
	}
	loaded = mustReadLegacy(t, dir)
	if loaded.Language != "en" {
		t.Fatalf("trimmed Language = %q, want en", loaded.Language)
	}
}

func TestPrivacyPreferencesDefaultsAndRoundTrip(t *testing.T) {
	defaults := DefaultPreferences()
	if defaults.PrivateReadReceipts || defaults.DisableTypingNotifications {
		t.Fatalf("unexpected privacy defaults: private=%v disableTyping=%v", defaults.PrivateReadReceipts, defaults.DisableTypingNotifications)
	}

	dir := t.TempDir()
	// Legacy preferences.json without privacy fields keeps backward-compatible defaults.
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"theme":"mocha"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := mustReadLegacy(t, dir)
	if loaded.PrivateReadReceipts || loaded.DisableTypingNotifications || loaded.KeepIdentifiersInReports {
		t.Fatalf("legacy load privacy = (%v, %v), want (false, false)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}

	prefs := DefaultPreferences()
	prefs.PrivateReadReceipts = true
	prefs.DisableTypingNotifications = true
	cloned := prefs.Clone()
	if !cloned.PrivateReadReceipts || !cloned.DisableTypingNotifications {
		t.Fatalf("Clone() dropped privacy fields: %+v", cloned)
	}

	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	loaded = mustReadLegacy(t, dir)
	if !loaded.PrivateReadReceipts || !loaded.DisableTypingNotifications {
		t.Fatalf("round-trip privacy = (%v, %v), want (true, true)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}

	prefs.PrivateReadReceipts = false
	prefs.DisableTypingNotifications = false
	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatalf("SavePreferences reset: %v", err)
	}
	loaded = mustReadLegacy(t, dir)
	if loaded.PrivateReadReceipts || loaded.DisableTypingNotifications || loaded.KeepIdentifiersInReports {
		t.Fatalf("reset round-trip privacy = (%v, %v), want (false, false)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}
}

func TestSendKeyPreferenceLoad(t *testing.T) {
	dir := t.TempDir()
	if got := mustReadLegacy(t, dir).SendKey; got != SendKeyEnter {
		t.Fatalf("default SendKey = %q, want %q", got, SendKeyEnter)
	}

	prefs := DefaultPreferences()
	prefs.SendKey = SendKeyShiftEnter
	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	if got := mustReadLegacy(t, dir).SendKey; got != SendKeyShiftEnter {
		t.Fatalf("loaded SendKey = %q, want %q", got, SendKeyShiftEnter)
	}

	raw := []byte(`{"send_key":"invalid"}`)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatalf("write raw prefs: %v", err)
	}
	if got := mustReadLegacy(t, dir).SendKey; got != SendKeyEnter {
		t.Fatalf("invalid SendKey = %q, want %q", got, SendKeyEnter)
	}
}

func TestMediaCachePreferenceLoad(t *testing.T) {
	dir := t.TempDir()
	p := DefaultPreferences()
	for _, tc := range []struct{ mb, want int }{
		{2048, 2048}, {MediaCacheUnlimited, MediaCacheUnlimited}, {0, 1024}, {-2, 1024}, {99999, 1024},
	} {
		p.MediaCacheMB = tc.mb
		if err := writeLegacyPrefs(dir, p); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).MediaCacheMB; got != tc.want {
			t.Errorf("MediaCacheMB %d loaded as %d, want %d", tc.mb, got, tc.want)
		}
	}
	for _, tc := range []struct{ days, want int }{
		{7, 7}, {30, 30}, {90, 90}, {365, 365}, {MediaCacheAgeUnlimited, MediaCacheAgeUnlimited},
		{0, DefaultMediaCacheMaxAgeDays}, {-2, DefaultMediaCacheMaxAgeDays}, {MaxMediaCacheMaxAgeDays + 1, DefaultMediaCacheMaxAgeDays},
	} {
		p.MediaCacheMaxAgeDays = tc.days
		if err := writeLegacyPrefs(dir, p); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).MediaCacheMaxAgeDays; got != tc.want {
			t.Errorf("MediaCacheMaxAgeDays %d loaded as %d, want %d", tc.days, got, tc.want)
		}
	}
	if got := MediaCacheMaxAge(MediaCacheAgeUnlimited); got != 0 {
		t.Errorf("MediaCacheMaxAge(unlimited) = %v, want 0", got)
	}
	if got := MediaCacheMaxAge(30); got != 30*24*time.Hour {
		t.Errorf("MediaCacheMaxAge(30) = %v, want 720h", got)
	}
	if got := DefaultPreferences().HistoryMaxAgeDays; got != HistoryAgeUnlimited {
		t.Errorf("default HistoryMaxAgeDays = %d, want unlimited", got)
	}
	for _, tc := range []struct{ days, want int }{
		{30, 30}, {90, 90}, {180, 180}, {365, 365}, {HistoryAgeUnlimited, HistoryAgeUnlimited},
		{0, DefaultHistoryMaxAgeDays}, {-2, DefaultHistoryMaxAgeDays}, {MaxHistoryMaxAgeDays + 1, DefaultHistoryMaxAgeDays},
	} {
		p.HistoryMaxAgeDays = tc.days
		if err := writeLegacyPrefs(dir, p); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).HistoryMaxAgeDays; got != tc.want {
			t.Errorf("HistoryMaxAgeDays %d loaded as %d, want %d", tc.days, got, tc.want)
		}
	}
	if got := HistoryMaxAge(HistoryAgeUnlimited); got != 0 {
		t.Errorf("HistoryMaxAge(unlimited) = %v, want 0", got)
	}
	if got := HistoryMaxAge(90); got != 90*24*time.Hour {
		t.Errorf("HistoryMaxAge(90) = %v, want 2160h", got)
	}
}

func TestMemoryLimitPreferences(t *testing.T) {
	defaults := DefaultPreferences()
	if defaults.MemoryLimitEnabled || defaults.MemoryLimitMB != DefaultMemoryLimitMB {
		t.Fatalf("memory limit defaults = (%v, %d), want (false, %d)", defaults.MemoryLimitEnabled, defaults.MemoryLimitMB, DefaultMemoryLimitMB)
	}
	dir := t.TempDir()
	prefs := defaults
	prefs.MemoryLimitEnabled = true
	prefs.MemoryLimitMB = 256
	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatal(err)
	}
	loaded := mustReadLegacy(t, dir)
	if !loaded.MemoryLimitEnabled || loaded.MemoryLimitMB != 256 {
		t.Fatalf("loaded memory limit = (%v, %d), want (true, 256)", loaded.MemoryLimitEnabled, loaded.MemoryLimitMB)
	}
	for _, tc := range []struct{ mb, want int }{
		{MinMemoryLimitMB, MinMemoryLimitMB}, {MaxMemoryLimitMB, MaxMemoryLimitMB},
		{0, DefaultMemoryLimitMB}, {MinMemoryLimitMB - 1, DefaultMemoryLimitMB}, {MaxMemoryLimitMB + 1, DefaultMemoryLimitMB},
	} {
		prefs.MemoryLimitMB = tc.mb
		if err := writeLegacyPrefs(dir, prefs); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).MemoryLimitMB; got != tc.want {
			t.Errorf("MemoryLimitMB %d loaded as %d, want %d", tc.mb, got, tc.want)
		}
	}
	prefs.MemoryCacheMB = 256
	prefs.MemoryLimitMB = 128
	if err := writeLegacyPrefs(dir, prefs); err != nil {
		t.Fatal(err)
	}
	if got := mustReadLegacy(t, dir); got.MemoryCacheMB != 32 {
		t.Fatalf("loaded in-memory media cache = %d, want 32 pinned by memory limit", got.MemoryCacheMB)
	}
}

func TestChatScalePreferences(t *testing.T) {
	dir := t.TempDir()
	p := DefaultPreferences()
	if p.ChatTextScale != 100 || p.ChatImageScale != 100 || p.ChatMessageGroupGap != 14 {
		t.Fatal("unexpected chat scale defaults")
	}
	for _, tc := range []struct{ text, image, wantText, wantImage int }{
		{125, 160, 125, 160}, {0, -1, 100, 100}, {-1, 0, 100, 100}, {1, 1, 75, 50}, {999, 999, 150, 200}, {102, 104, 100, 100}, {103, 105, 105, 110},
	} {
		p.ChatTextScale, p.ChatImageScale = tc.text, tc.image
		if err := writeLegacyPrefs(dir, p); err != nil {
			t.Fatal(err)
		}
		got := mustReadLegacy(t, dir)
		if got.ChatTextScale != tc.wantText || got.ChatImageScale != tc.wantImage {
			t.Errorf("%+v: got %d, %d", tc, got.ChatTextScale, got.ChatImageScale)
		}
	}
	for _, tc := range []struct{ gap, want int }{
		{0, 0}, {-5, 0}, {1, 2}, {13, 14}, {14, 14}, {20, 20}, {99, 32},
	} {
		p.ChatMessageGroupGap = tc.gap
		if err := writeLegacyPrefs(dir, p); err != nil {
			t.Fatal(err)
		}
		if got := mustReadLegacy(t, dir).ChatMessageGroupGap; got != tc.want {
			t.Errorf("gap %d: got %d, want %d", tc.gap, got, tc.want)
		}
	}
}

func TestFontFamilyPreferencesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := DefaultPreferences()
	if p.FontFamily != "" || p.ChatFontFamily != "" || p.MonoFontFamily != "" {
		t.Fatalf("unexpected font defaults: %q %q %q", p.FontFamily, p.ChatFontFamily, p.MonoFontFamily)
	}
	p.FontFamily = "Inter"
	p.ChatFontFamily = "Noto Serif CJK SC"
	p.MonoFontFamily = "JetBrains Mono"
	cloned := p.Clone()
	if cloned.FontFamily != p.FontFamily || cloned.ChatFontFamily != p.ChatFontFamily || cloned.MonoFontFamily != p.MonoFontFamily {
		t.Fatalf("Clone() dropped font fields: %+v", cloned)
	}
	if err := writeLegacyPrefs(dir, p); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	got := mustReadLegacy(t, dir)
	if got.FontFamily != "Inter" || got.ChatFontFamily != "Noto Serif CJK SC" || got.MonoFontFamily != "JetBrains Mono" {
		t.Fatalf("loaded fonts = (%q, %q, %q)", got.FontFamily, got.ChatFontFamily, got.MonoFontFamily)
	}

	raw := []byte(`{"font_family":"  Inter  ","chat_font_family":"Bad, Name","mono_font_family":"\"Quoted\""}`)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	got = mustReadLegacy(t, dir)
	if got.FontFamily != "Inter" || got.ChatFontFamily != "" || got.MonoFontFamily != "" {
		t.Fatalf("normalized fonts = (%q, %q, %q), want (Inter, empty, empty)", got.FontFamily, got.ChatFontFamily, got.MonoFontFamily)
	}
}

func TestFormatFontStacks(t *testing.T) {
	if got := FormatUIFontStack(""); got != "" {
		t.Errorf("FormatUIFontStack(empty) = %q, want empty", got)
	}
	if got := FormatUIFontStack("Inter"); got != `"Inter", system-ui` {
		t.Errorf("FormatUIFontStack(Inter) = %q", got)
	}
	if got := FormatUIFontStack("Bad, Font"); got != "" {
		t.Errorf("FormatUIFontStack(invalid) = %q, want empty", got)
	}

	for _, tc := range []struct{ chat, ui, want string }{
		{"", "", ""},
		{"", "Inter", `"Inter", system-ui`},
		{"Literata", "", `"Literata", system-ui`},
		{"Literata", "Inter", `"Literata", "Inter", system-ui`},
		{"inter", "Inter", `"inter", system-ui`},
	} {
		if got := FormatChatFontStack(tc.chat, tc.ui); got != tc.want {
			t.Errorf("FormatChatFontStack(%q, %q) = %q, want %q", tc.chat, tc.ui, got, tc.want)
		}
	}

	if got := FormatMonoFontStack(""); got != "monospace" {
		t.Errorf("FormatMonoFontStack(empty) = %q, want monospace", got)
	}
	if got := FormatMonoFontStack("JetBrains Mono"); got != `"JetBrains Mono", monospace` {
		t.Errorf("FormatMonoFontStack(JetBrains Mono) = %q", got)
	}
}

func TestLoadPreferencesRejectsInvalidJSON(t *testing.T) {
	for _, raw := range []string{
		"{\"auto_away_minutes\":9,\"auto_away_minutes\":7}",
		"{\"auto_away_minutes\":9,\"language\":\"\xff\"}",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, prefsFile), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readLegacyPreferences(dir); err == nil {
			t.Fatal("accepted invalid preferences")
		}
	}
}

func TestLoadPreferencesWrittenByJSONV1(t *testing.T) {
	dir := t.TempDir()
	prefs := DefaultPreferences()
	prefs.AutoAwayMinutes = 0
	raw, err := jsonv1.Marshal(prefs)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, prefsFile), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := mustReadLegacy(t, dir); got.AutoAwayMinutes != 0 {
		t.Fatalf("legacy preferences lost setting: %d", got.AutoAwayMinutes)
	}
}

// writeLegacyPrefs writes prefs as the preferences.json older versions kept
// in dir.
func writeLegacyPrefs(dir string, prefs Preferences) error {
	raw, err := json.Marshal(prefs, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, prefsFile), raw, 0o600)
}

func TestInterfaceScalePreference(t *testing.T) {
	if p := DefaultPreferences(); p.InterfaceScale != 100 {
		t.Fatalf("default interface scale = %d", p.InterfaceScale)
	}
	for _, tc := range []struct{ in, want int }{
		{0, 100}, {-10, 100}, {1, 80}, {80, 80}, {94, 90}, {95, 100}, {120, 120}, {149, 150}, {999, 150},
	} {
		if got := NormalizeInterfaceScale(tc.in); got != tc.want {
			t.Errorf("NormalizeInterfaceScale(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	s, ok := LookupSetting("appearance.interface_scale")
	if !ok || s.Kind != SettingInt || s.Scope != ScopeDevice || !s.HasRange || s.Min != MinInterfaceScale || s.Max != MaxInterfaceScale || s.Step != InterfaceScaleStep {
		t.Fatalf("appearance.interface_scale = %+v, %v", s, ok)
	}
}
