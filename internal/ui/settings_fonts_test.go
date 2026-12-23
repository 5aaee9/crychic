// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/locales"
)

func waitFontPicker(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(uiWaitLimit)
	for time.Now().Before(deadline) {
		app.Settle()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestSettingsFontPickerFlow(t *testing.T) {
	dir := t.TempDir()
	prefsStore := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, prefsStore, loggedInStoreForI18nTest())

	gate := make(chan struct{})
	var loads atomic.Int32
	a.systemFontsLoader = func() []core.SystemFontFamily {
		loads.Add(1)
		<-gate
		return []core.SystemFontFamily{
			{Name: "Fira Code", Monospace: true},
			{Name: "Inter", Monospace: false},
			{Name: "JetBrains Mono", Monospace: true},
			{Name: "Literata", Monospace: false},
			{Name: "Noto Sans", Monospace: false},
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{
		Locale: "en-US",
		OS:     core.OSLinux,
		Idiom:  core.IdiomDesktop,
	}))
	a.openSettingsTab("interface")
	app.Settle()

	requireTexts(t, app, "Fonts", "Interface Font", "Chat Font", "Monospace Font", "System default", "Same as interface")
	if loads.Load() != 0 {
		t.Fatalf("system fonts loaded eagerly before opening picker: %d", loads.Load())
	}

	// Open Interface Font picker: loader runs async without blocking UI.
	app.Press("id:settings-font-interface-row")
	app.Settle()
	app.Find("id:settings-font-picker-page")
	app.Find("id:settings-font-preview-sample")
	if !app.Find("id:settings-font-reset").Props.Disabled {
		t.Fatal("reset should be disabled at system default")
	}
	if app.Exists("id:settings-font-mono-filter") {
		t.Fatal("monospace filter should not show on interface font picker")
	}

	close(gate)
	waitFontPicker(t, app, "interface font list ready", func() bool {
		return app.Exists(`id:settings-font-list >> text:"Inter"`)
	})
	if loads.Load() != 1 {
		t.Fatalf("load count = %d, want 1", loads.Load())
	}

	// Pick Inter and verify preview + reset enabled + live UI update.
	app.Press(`id:settings-font-list >> text:"Inter"`)
	app.Settle()
	if got := app.Find("id:settings-font-preview-sample").TextStyle.Font.Family; got != `"Inter", system-ui` {
		t.Fatalf("interface preview font = %q, want %q", got, `"Inter", system-ui`)
	}
	if app.Find("id:settings-font-reset").Props.Disabled {
		t.Fatal("reset should be enabled after picking Inter")
	}

	// Navigate back and verify subtitle reflects Inter, then open Chat Font picker.
	app.Press("label:Back")
	app.Settle()
	app.Find(`id:settings-font-interface-row >> text:"Inter"`)

	app.Press("id:settings-font-chat-row")
	app.Settle()
	if loads.Load() != 1 {
		t.Fatalf("font list should stay cached within settings session, loads = %d", loads.Load())
	}
	// Default row shows Same as interface with active UI font subtitle.
	app.Find(`id:settings-font-list >> label:"Same as interface" >> text:"Inter"`)

	// Search for Literata and select it.
	app.Type("id:settings-font-search >> role:textbox", "lit")
	app.Settle()
	app.Find("id:settings-font-list >> text:Literata")
	if app.Exists("id:settings-font-list >> text:Noto Sans") {
		t.Fatal("search did not filter out Noto Sans")
	}
	app.Press("id:settings-font-list >> text:Literata")
	app.Settle()
	if got := app.Find("id:settings-font-preview-sample").TextStyle.Font.Family; got != `"Literata", "Inter", system-ui` {
		t.Fatalf("chat preview font = %q, want %q", got, `"Literata", "Inter", system-ui`)
	}

	// Clear filter and search with no match shows empty state.
	app.Press("id:settings-font-search >> role:button")
	app.Settle()
	app.Type("id:settings-font-search >> role:textbox", "nonexistentfont")
	app.Settle()
	app.Find("id:settings-font-picker-page >> text:No matching fonts")

	// Header reset button clears Chat Font back to Same as interface.
	app.Press("id:settings-font-reset")
	app.Settle()
	if a.chatFontFamilyName() != "" {
		t.Fatalf("chatFontFamilyName() = %q after reset, want empty", a.chatFontFamilyName())
	}
	if !app.Find("id:settings-font-reset").Props.Disabled {
		t.Fatal("reset should be disabled after resetting chat font")
	}
	if got := app.Find("id:settings-font-preview-sample").TextStyle.Font.Family; got != `"Inter", system-ui` {
		t.Fatalf("chat preview after reset = %q, want %q", got, `"Inter", system-ui`)
	}

	// Open Monospace picker: defaults to monospace-only filter, All toggle reveals proportional fonts.
	app.Press("label:Back")
	app.Settle()
	app.Press("id:settings-font-monospace-row")
	app.Settle()
	app.Find("id:settings-font-mono-filter")
	app.Find("id:settings-font-list >> text:JetBrains Mono")
	if app.Exists("id:settings-font-list >> text:Literata") {
		t.Fatal("monospace filter should hide proportional font Literata")
	}

	app.Press("id:settings-font-mono-filter >> text:All")
	app.Settle()
	app.Find("id:settings-font-list >> text:Literata")

	app.Press("id:settings-font-list >> text:JetBrains Mono")
	app.Settle()
	if got := app.Find("id:settings-font-preview-sample").TextStyle.Font.Family; got != `"JetBrains Mono", monospace` {
		t.Fatalf("mono preview font = %q, want %q", got, `"JetBrains Mono", monospace`)
	}

	// Live language switch updates labels without breaking the picker.
	a.setLanguage("zh-Hans")
	app.Settle()
	app.Find("id:settings-font-mono-filter >> text:等宽")
	app.Find("id:settings-font-mono-filter >> text:全部")

	prefsStore.Flush()
	saved := configtest.LoadPreferences(t, dir)
	if saved.FontFamily != "Inter" || saved.ChatFontFamily != "" || saved.MonoFontFamily != "JetBrains Mono" {
		t.Fatalf("persisted fonts = (%q, %q, %q)", saved.FontFamily, saved.ChatFontFamily, saved.MonoFontFamily)
	}
}

func TestSettingsFontPickerEmptySystemFonts(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	a.systemFontsLoader = func() []core.SystemFontFamily { return nil }

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{
		Locale: "en-US",
		OS:     core.OSLinux,
		Idiom:  core.IdiomDesktop,
	}))
	a.openSettingsTab("interface")
	app.Settle()
	app.Press("id:settings-font-interface-row")
	waitFontPicker(t, app, "empty font state", func() bool {
		return app.Exists("id:settings-font-picker-page >> text:No system fonts found")
	})
	app.Find("id:settings-font-list >> text:System default")
}

func TestSettingsFontsHiddenOnAndroid(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 900), nsgotest.Environment(mobileTestEnv()))
	a.openSettingsTab("interface")
	app.Settle()
	if app.Exists("id:settings-font-interface-row") || app.Exists(`text:"Fonts"`) {
		t.Fatal("font settings shown on Android, which lists no system fonts")
	}
	requireSettingsUnlisted(t, a, locales.Messages.SettingsFonts, locales.Messages.SettingsFontInterface, locales.Messages.SettingsFontChat, locales.Messages.SettingsFontMonospace)
}
