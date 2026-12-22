// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/json/jsontext"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/config/configtest"
)

// startWithSettingsFile starts a logged-in app with developer options on,
// taking overrides from w when it is set.
func startWithSettingsFile(t *testing.T, w *config.OverridesWatcher) (*App, *nsgotest.App, string) {
	t.Helper()
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, developerPrefs())
	if w != nil {
		w.Subscribe(func(o config.Overrides) { ps.SetOverrides(o.Device) })
	}
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	a.SetOverrides(w)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	return a, app, dir
}

func TestSettingsFileLocksSettings(t *testing.T) {
	cfg := t.TempDir()
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cfg, config.OverridesFile), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"chat": {"text_scale": 130, "name_disambiguation": false}, "nope": 1}`)
	w := config.NewOverridesWatcher(cfg)
	a, app, _ := startWithSettingsFile(t, w)
	if got := a.chatTextScale.GetUntracked(); got != 130 {
		t.Fatalf("chat text scale = %d, want settings.json's 130", got)
	}

	// Settings pages show the setting as set elsewhere, not as a control.
	a.openSettingsTab("general")
	app.Settle()
	if app.Exists("id:settings-name-disambiguation") {
		t.Fatal("the name disambiguation switch shows while settings.json sets it")
	}
	if !app.Exists("label:Set in settings.json") {
		t.Fatal("no lock marks the setting settings.json sets")
	}

	// A change elsewhere cannot move it.
	a.setNameDisambiguation(true)
	app.Settle()
	if a.nameDisambiguation.GetUntracked() {
		t.Fatal("a change won over settings.json")
	}

	write(`{}`)
	w.Reload()
	app.Settle()
	if !app.Exists("id:settings-name-disambiguation") || a.chatTextScale.GetUntracked() != config.DefaultChatTextScale {
		t.Fatal("removing the override does not restore the control and the saved value")
	}
}

func TestApplyPrefsFollowsStoreChanges(t *testing.T) {
	a, app, _ := startWithSettingsFile(t, nil)
	a.prefsStore.Update(func(p *config.Preferences) { p.Accent = config.AccentMauve; p.SendKey = config.SendKeyShiftEnter })
	app.Settle()
	if a.accentColor.GetUntracked() != config.AccentMauve || a.sendKeyMode() != config.SendKeyShiftEnter {
		t.Fatalf("accent %q, send key %q", a.accentColor.GetUntracked(), a.sendKeyMode())
	}
	// A preview that was never saved is left alone by unrelated changes.
	a.previewAccentColor(config.AccentRed)
	a.prefsStore.Update(func(p *config.Preferences) { p.ChatImageScale = 150 })
	app.Settle()
	if a.accentColor.GetUntracked() != config.AccentRed || a.chatImageScale.GetUntracked() != 150 {
		t.Fatalf("accent %q, image scale %d", a.accentColor.GetUntracked(), a.chatImageScale.GetUntracked())
	}
}

// What a setting changes outside the interface follows it from the settings
// pages and from settings.json alike.
func TestSettingEffectsFollowEverySource(t *testing.T) {
	level := zerolog.GlobalLevel()
	t.Cleanup(func() { zerolog.SetGlobalLevel(level) })
	a, app, _ := startWithSettingsFile(t, nil)
	check := func(source, language string, want zerolog.Level) {
		t.Helper()
		app.Settle()
		if got := i18n.Language(a.rootCx); got != language {
			t.Errorf("%s: language %q, want %q", source, got, language)
		}
		if zerolog.GlobalLevel() != want || a.logLevel.GetUntracked() != want {
			t.Errorf("%s: log level %v, shown %v, want %v", source, zerolog.GlobalLevel(), a.logLevel.GetUntracked(), want)
		}
	}
	app.Post(func() { a.setLanguage("zh-Hans"); a.setLogLevel(zerolog.DebugLevel) })
	check("page", "zh-Hans", zerolog.DebugLevel)
	a.prefsStore.SetOverrides(map[string]jsontext.Value{
		"appearance.language": jsontext.Value(`"en-US"`), "developer.log_level": jsontext.Value(`"warn"`),
	})
	check("file", "en", zerolog.WarnLevel)
	a.prefsStore.SetOverrides(nil)
	check("restored", "zh-Hans", zerolog.DebugLevel)
}

func TestTranslationCacheFollowsSettings(t *testing.T) {
	a, app, dir := startWithSettingsFile(t, nil)
	db, err := cache.Open(filepath.Join(dir, "cache.db"), 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.SetTranslationCache(db)
	for _, source := range []string{"page", "file"} {
		now := time.Now()
		db.PutTranslation("key", "room", "event", []byte("text"), now.Add(time.Hour), now)
		if _, _, ok := db.GetTranslation("key", now); !ok {
			t.Fatal("missing test translation")
		}
		if source == "page" {
			a.saveTranslationPrefs(func(p *config.TranslationPrefs) { p.CacheEnabled = false })
		} else {
			a.prefsStore.SetOverrides(map[string]jsontext.Value{"translation.cache": jsontext.Value("false")})
		}
		app.Settle()
		if _, _, ok := db.GetTranslation("key", now); ok {
			t.Fatalf("%s left cached translations after disabling storage", source)
		}
		a.saveTranslationPrefs(func(p *config.TranslationPrefs) { p.CacheEnabled = true })
		app.Settle()
	}
}

func TestAccountOverridesRefreshLinkPreviews(t *testing.T) {
	a, app, _ := startWithSettingsFile(t, nil)
	app.Settle()
	before := a.rev.GetUntracked()
	a.accountPrefs().SetOverrides(map[string]jsontext.Value{"privacy.url_previews": jsontext.Value("false")})
	app.Settle()
	if !a.disableURLPreviews.Get() || a.rev.GetUntracked() == before {
		t.Fatal("link preview resources still use the old policy")
	}
}

func TestMemoryOverrideLeavesSavedCacheSizeAlone(t *testing.T) {
	t.Cleanup(func() { applyGoMemoryLimit(false, 0) })
	a, app, _ := startWithSettingsFile(t, nil)
	a.setMediaMemory(256, 1024)
	app.Settle()
	a.prefsStore.SetOverrides(map[string]jsontext.Value{"developer.memory.limit": jsontext.Value("true"), "developer.memory.limit_mb": jsontext.Value("128")})
	app.Settle()
	if got := a.memoryCacheMB.GetUntracked(); got != 32 {
		t.Fatalf("limited cache = %d", got)
	}
	a.prefsStore.SetOverrides(nil)
	app.Settle()
	if got := a.memoryCacheMB.GetUntracked(); got != 256 {
		t.Fatalf("restored cache = %d", got)
	}
}
