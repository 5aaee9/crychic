// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
)

func resetUIScale(t *testing.T) {
	t.Cleanup(func() { setUIScale(config.DefaultInterfaceScale) })
}

func near(got, want core.Points) bool { return got > want-0.5 && got < want+0.5 }

func TestInterfaceScaleControl(t *testing.T) {
	resetUIScale(t)
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))
	a.openSettingsTab("interface")
	app.Settle()
	const row = "id:settings-interface-scale"
	before := app.Find(row).Frame.Size.Height
	requireTexts(t, app, "100%")

	app.Press(row)
	app.Settle()
	app.Press(`role:menuitemradio "150%"`)
	app.Settle()
	if a.interfaceScalePct() != 150 || uiScale() != 1.5 {
		t.Fatalf("scale = %d%% (%v), want 150%%", a.interfaceScalePct(), uiScale())
	}
	// The interface is built again at the new size, and the settings page
	// the scale was picked on stays open.
	if !app.Exists(row) {
		t.Fatal("settings closed when the interface scale changed")
	}
	if got := app.Find(row).Frame.Size.Height; !near(got, before*1.5) {
		t.Fatalf("row height %v at 150%%, want %v", got, before*1.5)
	}
	a.prefsStore.Flush()
	if p := configtest.LoadPreferences(t, dir); p.InterfaceScale != 150 {
		t.Fatalf("saved scale = %d", p.InterfaceScale)
	}

	app.Press(row)
	app.Settle()
	app.Press(`role:menuitemradio "100%"`)
	app.Settle()
	if got := app.Find(row).Frame.Size.Height; a.interfaceScalePct() != 100 || !near(got, before) {
		t.Fatalf("back at %d%%: row height %v, want %v", a.interfaceScalePct(), got, before)
	}
}

func TestInterfaceScaleStartsAtSavedScale(t *testing.T) {
	resetUIScale(t)
	prefs := config.DefaultPreferences()
	prefs.InterfaceScale = 120
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	a.openSettingsTab("interface")
	app.Settle()
	if uiScale() != 1.2 {
		t.Fatalf("scale at start = %v", uiScale())
	}
	requireTexts(t, app, "120%")
	setUIScale(100)
	if got := app.Find("id:settings-interface-scale").Frame.Size.Height; !near(got, 48*1.2) {
		t.Fatalf("row height %v, want %v", got, 48*1.2)
	}
}

func TestInterfaceScaleKeepsDraftAndNarrowsLayout(t *testing.T) {
	resetUIScale(t)
	a, app, _, _, _ := newJumpBackTestApp(t, 2, 1200, 720, nil)
	app.Type(composerEditorSel, "draft")
	app.Advance(0)
	h := app.Find(composerEditorSel).Frame.Size.Height
	sidebar := a.clampedLeftRoomWidth()
	if a.layoutMode() != layoutFull {
		t.Fatalf("1200 points at 100%% = %v, want full", a.layoutMode())
	}
	a.setInterfaceScale(150)
	app.Settle()
	// 1200 points hold 800 points of the interface at 150% (half mode).
	if a.layoutMode() != layoutHalf {
		t.Fatalf("at 150%%: mode=%v, want half", a.layoutMode())
	}
	if got := a.clampedLeftRoomWidth(); !near(got, sidebar*1.5) {
		t.Fatalf("room list %v wide at 150%%, want %v", got, sidebar*1.5)
	}
	if got := app.Find(composerEditorSel).Frame.Size.Height; got <= h || a.composer.markdownUntracked() != "draft" {
		t.Fatalf("draft at 150%%: height %v -> %v, text %q", h, got, a.composer.markdownUntracked())
	}
	a.setInterfaceScale(80)
	app.Settle()
	if got := app.Find(composerEditorSel).Frame.Size.Height; got >= h {
		t.Fatalf("draft at 80%%: height %v -> %v", h, got)
	}
}

func TestMobileBaseInterfaceScale(t *testing.T) {
	cases := []struct {
		name   string
		os     core.OS
		idiom  core.Idiom
		window core.Size
		bar    core.Points
		pct    int
		want   float32
	}{
		{"ios phone standard", core.OSIOS, core.IdiomPhone, core.Size{Width: 393, Height: 852}, 0, 100, 1.1},
		{"ios phone landscape", core.OSIOS, core.IdiomPhone, core.Size{Width: 852, Height: 393}, 0, 100, 1.1},
		{"android phone standard", core.OSAndroid, core.IdiomPhone, core.Size{Width: 412, Height: 915}, 0, 100, 1.1},
		{"ios phone display zoom", core.OSIOS, core.IdiomPhone, core.Size{Width: 320, Height: 693}, 0, 100, 1.0},
		{"android phone narrow", core.OSAndroid, core.IdiomPhone, core.Size{Width: 320, Height: 700}, 0, 100, 1.0},
		{"phone ramp 328", core.OSIOS, core.IdiomPhone, core.Size{Width: 328, Height: 700}, 0, 100, 1.02},
		{"phone ramp 340", core.OSAndroid, core.IdiomPhone, core.Size{Width: 340, Height: 700}, 0, 100, 1.06},
		{"phone ramp 352", core.OSIOS, core.IdiomPhone, core.Size{Width: 352, Height: 700}, 0, 100, 1.08},
		{"phone ramp 360", core.OSIOS, core.IdiomPhone, core.Size{Width: 360, Height: 780}, 0, 100, 1.1},
		{"ipad tablet", core.OSIOS, core.IdiomTablet, core.Size{Width: 820, Height: 1180}, 0, 100, 1.0},
		{"android tablet", core.OSAndroid, core.IdiomTablet, core.Size{Width: 800, Height: 1280}, 0, 100, 1.0},
		{"foldable folded with vertical bar", core.OSIOS, core.IdiomPhone, core.Size{Width: 466, Height: 678}, 84, 100, 1.1},
		{"foldable narrow with vertical bar", core.OSIOS, core.IdiomPhone, core.Size{Width: 404, Height: 678}, 84, 100, 1.0},
		{"foldable unfolded", core.OSIOS, core.IdiomPhone, core.Size{Width: 951, Height: 669}, 84, 100, 1.0},
		{"desktop linux", core.OSLinux, core.IdiomDesktop, core.Size{Width: 390, Height: 844}, 0, 100, 1.0},
		{"ios phone 120pct", core.OSIOS, core.IdiomPhone, core.Size{Width: 393, Height: 852}, 0, 120, 1.1 * 1.2},
		{"android phone 120pct", core.OSAndroid, core.IdiomPhone, core.Size{Width: 412, Height: 915}, 0, 120, 1.1 * 1.2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := uiScaleForEnv(tc.os, tc.idiom, tc.window, tc.bar, tc.pct); got != tc.want {
				t.Fatalf("uiScaleForEnv = %v, want %v", got, tc.want)
			}
		})
	}

	if got := uiScaleForOS("android", 100); got != 1.1 {
		t.Fatalf("android 100%% = %v, want 1.1", got)
	}
	if got := uiScaleForOS("ios", 100); got != 1.1 {
		t.Fatalf("ios 100%% = %v, want 1.1", got)
	}
	if got := uiScaleForOS("android", 120); got != 1.1*1.2 {
		t.Fatalf("android 120%% = %v, want %v", got, float32(1.1*1.2))
	}
	if got := uiScaleForOS("linux", 100); got != 1 {
		t.Fatalf("linux 100%% = %v, want 1", got)
	}
}

func TestMobileAdaptiveScaleInRoot(t *testing.T) {
	resetUIScale(t)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	env := core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(393, 852), nsgotest.Environment(env))
	app.Settle()

	if got := uiScale(); got != 1.1 {
		t.Fatalf("ios phone 393x852 scale = %v, want 1.1", got)
	}
	if got := a.effectiveUIScale.GetUntracked(); got != 1.1 {
		t.Fatalf("effectiveUIScale = %v, want 1.1", got)
	}

	// Rotation keeps the same short edge and scale.
	app.Resize(852, 393)
	app.Settle()
	if got := uiScale(); got != 1.1 {
		t.Fatalf("ios phone landscape 852x393 scale = %v, want 1.1", got)
	}

	// Display Zoom / compact phone drops base scale back to 1.0.
	app.Resize(320, 693)
	app.Settle()
	if got := uiScale(); got != 1.0 {
		t.Fatalf("ios phone display zoom 320x693 scale = %v, want 1.0", got)
	}

	// Tablet-sized unfolded state drops base scale to 1.0.
	app.Resize(951, 669)
	app.Settle()
	if got := uiScale(); got != 1.0 {
		t.Fatalf("ios phone unfolded 951x669 scale = %v, want 1.0", got)
	}

	// Tablet idiom stays at 1.0 regardless of size.
	env.Idiom = core.IdiomTablet
	app.SetEnvironment(env)
	app.Resize(393, 852)
	app.Settle()
	if got := uiScale(); got != 1.0 {
		t.Fatalf("ios tablet scale = %v, want 1.0", got)
	}
}
