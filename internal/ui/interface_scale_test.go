// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/state"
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
	if got := app.Find(composerEditorSel).Frame.Size.Height; got <= h || a.composer.text.GetUntracked() != "draft" {
		t.Fatalf("draft at 150%%: height %v -> %v, text %q", h, got, a.composer.text.GetUntracked())
	}
	a.setInterfaceScale(80)
	app.Settle()
	if got := app.Find(composerEditorSel).Frame.Size.Height; got >= h {
		t.Fatalf("draft at 80%%: height %v -> %v", h, got)
	}
}

func TestRowEstimatesFollowInterfaceScale(t *testing.T) {
	resetUIScale(t)
	rows := []chatRow{
		{Kind: chatRowMessage, Msg: &state.Message{Body: "Hello there, this message wraps over a few lines when the row is narrow enough to need it."}},
		{Kind: chatRowMessage, Msg: &state.Message{Body: "Pick one", Poll: &state.Poll{Question: "Lunch?", Answers: []state.PollAnswer{{Text: "Noodles"}, {Text: "Rice"}}}}},
		{Kind: chatRowDayDivider},
	}
	for _, r := range rows {
		setUIScale(100)
		base := estimateChatRowHeight(r, 600)
		setUIScale(150)
		// The same row in a pane as many points wider takes the same lines.
		if got := estimateChatRowHeight(r, 900); !near(got, base*1.5) {
			t.Errorf("%v row at 150%%: %v, want %v", r.Kind, got, base*1.5)
		}
	}
}

func TestAndroidBaseInterfaceScale(t *testing.T) {
	if got := uiScaleForOS("android", 100); got != 1.1 {
		t.Fatalf("android 100%% = %v, want 1.1", got)
	}
	if got := uiScaleForOS("android", 120); got != 1.1*1.2 {
		t.Fatalf("android 120%% = %v, want %v", got, float32(1.1*1.2))
	}
	if got := uiScaleForOS("linux", 100); got != 1 {
		t.Fatalf("linux 100%% = %v, want 1", got)
	}
}
