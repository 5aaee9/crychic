// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/assets"
	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// schemePal is the palette of family's default variant in an appearance.
func schemeRoles(family string, dark bool, accent config.AccentChoice) theme.Roles {
	return RolesFor(theme.Builtin.Members(family, dark)[0], theme.Look{Accent: accent})
}

func TestAllSchemesLightDarkAndContrast(t *testing.T) {
	for _, v := range theme.Builtin.Variants {
		for _, c := range []config.Contrast{config.ContrastSoft, config.ContrastStandard, config.ContrastHard} {
			p := RolesFor(v, theme.Look{Contrast: c})
			if p.View.Dark() != v.Dark {
				t.Errorf("%s/%s View %#08x dark=%v", v.ID, c, uint32(p.View), p.View.Dark())
			}
			if r := theme.Contrast(p.View, p.Text); r < 4.5 {
				t.Errorf("%s/%s text contrast %.2f < 4.5", v.ID, c, r)
			}
		}
	}
}

func TestAccentChoicesPreserveAlphaAndContrast(t *testing.T) {
	for _, sc := range theme.Builtin.Variants {
		base := RolesFor(sc, theme.Look{})
		for _, ac := range theme.Accents {
			got := RolesFor(sc, theme.Look{Accent: ac.ID})
			if got.Danger != base.Danger || got.Success != base.Success {
				t.Errorf("%s accent=%q changed Danger/Success", sc.ID, ac.ID)
			}
			if got.Focus&0xff != base.Focus&0xff || got.Selection&0xff != base.Selection&0xff {
				t.Errorf("%s accent=%q changed Focus/Selection alpha", sc.ID, ac.ID)
			}
			if ac.ID != config.AccentDefault && got.Accent == base.Accent && ac.ID != config.AccentBlue {
				t.Errorf("%s accent=%q did not shift Accent", sc.ID, ac.ID)
			}
			if c := theme.Contrast(got.Accent, got.OnAccent); c < 3.0 {
				t.Errorf("%s accent=%q OnAccent contrast %.2f < 3.0 (bg=%#08x fg=%#08x)",
					sc.ID, ac.ID, c, uint32(got.Accent), uint32(got.OnAccent))
			}
		}
	}
}

func TestBuildTheme(t *testing.T) {
	th := BuildThemeFor(theme.Builtin.Lookup("nord-light", false), theme.Builtin.Lookup("nord", true), theme.Look{Accent: config.AccentMauve})
	nordDark := schemeRoles("Nord", true, config.AccentMauve)
	nordLight := schemeRoles("Nord", false, config.AccentMauve)
	if th.Dark.Background != nordDark.View || th.Dark.Accent != nordDark.Accent {
		t.Errorf("BuildThemeFor dark mismatch")
	}
	if th.Light.Background != nordLight.View || th.Light.Accent != nordLight.Accent {
		t.Errorf("BuildThemeFor light mismatch")
	}
	// nsgo's default hover states are blue and grey; a mauve accent must not hover blue.
	if th.Dark.AccentHover == core.DefaultTheme().Dark.AccentHover || th.Dark.SurfaceHover != nordDark.Hover {
		t.Errorf("BuildThemeFor dark hover states kept nsgo defaults")
	}
	// nsui.Slider fills its range with accentFill and fields read field.
	if c, _ := th.Dark.Color("accentFill"); c != nordDark.Accent {
		t.Errorf("accentFill = %#08x, want the accent %#08x", uint32(c), uint32(nordDark.Accent))
	}
	if c, _ := th.Light.Color("field"); c != nordLight.Field {
		t.Errorf("field = %#08x, want Field %#08x", uint32(c), uint32(nordLight.Field))
	}
	if th.Dark.Warning != nordDark.Warning || th.Dark.Success != nordDark.Success {
		t.Errorf("BuildThemeFor kept nsgo's warning and success colors")
	}
}

func TestBackdropSVGsCache(t *testing.T) {
	m1 := backdropSVGs(schemeRoles("Catppuccin", true, config.AccentDefault))
	m2 := backdropSVGs(schemeRoles("Catppuccin", true, config.AccentDefault))
	l1 := backdropSVGs(schemeRoles("Catppuccin", false, config.AccentDefault))
	if len(m1) != len(commBackdropSlots) || len(l1) != len(commBackdropSlots) {
		t.Fatalf("unexpected backdrop count: mocha=%d latte=%d", len(m1), len(l1))
	}
	if m1[0] != m2[0] {
		t.Errorf("expected cached SVG pointer reuse for same palette")
	}
	if m1[0] == l1[0] {
		t.Errorf("expected distinct backdrop SVGs for Mocha vs Latte")
	}
}

func TestSetupBackdropFollowsRoles(t *testing.T) {
	var dark *core.Signal[bool]
	shown := map[bool]bool{}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		dark = core.NewSignal(cx, true)
		return setupBackdrop(func() theme.Roles {
			shown[dark.Get()] = true
			return schemeRoles("Catppuccin", dark.Get(), config.AccentDefault)
		})
	}, nsgotest.Size(400, 400))
	app.Post(func() { dark.Set(false) })
	app.Settle()
	if !shown[true] || !shown[false] {
		t.Fatalf("backdrop read the roles for %v, want both appearances", shown)
	}
}

func TestAppAppearanceSystemAndSchemeSwitching(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.Appearance = config.AppearanceSystem
	prefs.LightScheme, prefs.DarkScheme = "nord-light", "nord"
	prefs.Accent = config.AccentGreen

	ps := config.NewPrefsStore(nil, prefs)
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 700), nsgotest.Environment(core.Environment{Dark: false}))
	// The first frame already shows the saved scheme.
	if got, want := a.rootCx.Theme().Light.Background, schemeRoles("Nord", false, config.AccentGreen).View; got != want {
		t.Fatalf("first frame Light.Background = %#08x, want %#08x", uint32(got), uint32(want))
	}
	app.Advance(0)

	if a.isDark() {
		t.Fatalf("expected light palette when AppearanceSystem and env.Dark=false")
	}
	if got, want := a.roles().View, schemeRoles("Nord", false, config.AccentGreen).View; got != want {
		t.Fatalf("light View = %#08x, want %#08x", uint32(got), uint32(want))
	}

	app.SetEnvironment(core.Environment{Dark: true})
	app.Advance(0)
	if !a.isDark() {
		t.Fatalf("expected dark palette when AppearanceSystem and env.Dark=true")
	}
	if got, want := a.roles().View, schemeRoles("Nord", true, config.AccentGreen).View; got != want {
		t.Fatalf("dark View = %#08x, want %#08x", uint32(got), uint32(want))
	}

	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()

	a.toggleTheme(rcx)
	app.Advance(0)
	if a.isDark() {
		t.Fatalf("expected toggleTheme from dark to switch to light")
	}
	if got := ps.Get(); got.Appearance != config.AppearanceLight || got.DarkScheme != "nord" || got.Accent != config.AccentGreen {
		t.Fatalf("toggleTheme did not preserve scheme/accent: %+v", got)
	}

	a.setScheme(false, "rose-pine-dawn")
	a.setScheme(true, "rose-pine")
	a.setAccentColor(config.AccentMauve)
	app.Advance(0)
	if got := rcx.Theme().Light.Background; got != schemeRoles("Rosé Pine", false, config.AccentMauve).View {
		t.Fatalf("cx.Theme() Light.Background = %#08x, want Rosé Pine Dawn", uint32(got))
	}
	if got := rcx.Theme().Dark.Accent; got != schemeRoles("Rosé Pine", true, config.AccentMauve).Accent {
		t.Fatalf("cx.Theme() Dark.Accent = %#08x, want Rosé Pine Mauve", uint32(got))
	}
}

func TestSettingsTabSwitchResetsScroll(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	a.openSettingsTab("interface")
	app.Settle()
	lightY := func() core.Points { return app.Find("text:Light >> nth=0").Bounds().Origin.Y }
	top := lightY()

	app.Press(`text:"Privacy & Security"`)
	app.Settle()
	app.Scroll("text:Export Room Keys", 100)
	app.Settle()
	app.Press(`text:"Interface"`)
	app.Settle()
	if got := lightY(); got != top {
		t.Fatalf("Light option after switching tabs at Y=%v, want initial Y=%v", got, top)
	}
}

func TestAppearanceSettingsControls(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)

	a.openSettingsTab("interface")
	app.Advance(0)

	app.Press("text:Light >> nth=0")
	app.Advance(0)
	if a.isDark() || ps.Get().Appearance != config.AppearanceLight {
		t.Fatalf("after clicking Light: dark=%v prefs=%+v", a.isDark(), ps.Get())
	}

	// The cards follow the light appearance now shown and pick its scheme alone.
	app.Press("id:scheme-card-gruvbox")
	app.Advance(0)
	if got := ps.Get(); got.LightScheme != "gruvbox-light" || got.DarkScheme != "" {
		t.Fatalf("after clicking Gruvbox: light=%q dark=%q", got.LightScheme, got.DarkScheme)
	}

	app.Press("id:settings-scheme-appearance >> text:Dark")
	app.Advance(0)
	app.Press("id:scheme-card-tokyo-night")
	app.Advance(0)
	app.Press("id:scheme-variant-tokyo-night")
	app.Advance(0)
	app.Press("text:Storm")
	app.Advance(0)
	if got := ps.Get(); got.LightScheme != "gruvbox-light" || got.DarkScheme != "tokyo-night-storm" || a.isDark() {
		t.Fatalf("after picking Tokyo Night Storm for dark: light=%q dark=%q dark shown=%v", got.LightScheme, got.DarkScheme, a.isDark())
	}
	app.Press("id:settings-scheme-appearance >> text:Light")
	app.Advance(0)

	app.Press("text:Hard")
	app.Advance(0)
	if ps.Get().Contrast != config.ContrastHard {
		t.Fatalf("after clicking Hard: contrast=%q", ps.Get().Contrast)
	}

	app.Press("label:Mauve")
	app.Advance(0)
	if ps.Get().Accent != config.AccentMauve {
		t.Fatalf("after clicking Mauve: accent=%q", ps.Get().Accent)
	}

	app.Press(`text:"System"`)
	app.Advance(0)
	if !a.isDark() || ps.Get().Appearance != config.AppearanceSystem {
		t.Fatalf("after clicking System (env.Dark=true): dark=%v prefs=%+v", a.isDark(), ps.Get())
	}

	ps.Flush()
	loaded := configtest.LoadPreferences(t, dir)
	if loaded.Appearance != config.AppearanceSystem || loaded.LightScheme != "gruvbox-light" || loaded.DarkScheme != "tokyo-night-storm" || loaded.Accent != config.AccentMauve {
		t.Fatalf("reloaded prefs mismatch: %+v", loaded)
	}
}

func TestSystemHighContrastHoldsHardBackgrounds(t *testing.T) {
	ps := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true, IncreaseContrast: true}))
	app.Advance(0)

	want := theme.Derive(theme.Builtin.Lookup("", true), theme.Look{Contrast: config.ContrastHard, HighContrast: true})
	if got := a.rootCx.Theme().Dark.Background; got != want.View {
		t.Fatalf("Dark.Background = %#08x, want the hard %#08x", uint32(got), uint32(want.View))
	}

	a.openSettingsTab("interface")
	app.Advance(0)
	if app.Enabled("id:settings-contrast >> role:radio >> nth=0") {
		t.Fatal("the contrast levels take input while the system holds them hard")
	}
}

func TestAccentSwatchesSkipTheSchemeOwnHue(t *testing.T) {
	ps := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	// Catppuccin Mocha's own accent is its blue.
	if len(app.QueryMounted("id:accent-blue")) != 0 {
		t.Fatal("the Blue swatch repeats Catppuccin's own accent")
	}
	a.setScheme(true, "gruvbox-dark")
	app.Advance(0)
	if len(app.QueryMounted("id:accent-blue")) == 0 {
		t.Fatal("the Blue swatch is missing under Gruvbox")
	}
}

func TestSystemAccentFollowsTheSystem(t *testing.T) {
	ps := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)
	if len(app.QueryMounted("id:accent-system")) != 0 {
		t.Fatal("the System swatch shows though the system reports no accent")
	}

	red := core.RGB(0xe01b24)
	app.SetAccentColor(red)
	app.Press("id:accent-system")
	app.Advance(0)
	if got := ps.Get().Accent; got != config.AccentSystem {
		t.Fatalf("accent = %q after pressing System", got)
	}
	hueNear := func(c, want core.Color) bool {
		d := math.Abs(theme.Hue(c) - theme.Hue(want))
		return math.Min(d, 360-d) < 4
	}
	if got := a.rootCx.Theme().Dark.Accent; !hueNear(got, red) {
		t.Fatalf("Dark.Accent = %#08x, not the system's red", uint32(got))
	}
	green := core.RGB(0x2ec27e)
	app.SetAccentColor(green)
	app.Advance(0)
	if got := a.rootCx.Theme().Dark.Accent; !hueNear(got, green) {
		t.Fatalf("Dark.Accent = %#08x after the system turned green", uint32(got))
	}
}

func TestCustomAccentSwatch(t *testing.T) {
	ps := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	app.Press("id:accent-custom")
	app.Advance(0)
	if len(app.QueryMounted("id:accent-custom-picker")) == 0 {
		t.Fatal("pressing the Custom swatch opened no color picker")
	}

	// Dragging shows the color without saving it; letting go saves it.
	a.previewAccentColor(config.CustomAccent(0xe01b24))
	app.Advance(0)
	if ps.Get().Accent != config.AccentDefault {
		t.Fatalf("a dragged color was saved: %q", ps.Get().Accent)
	}
	if got := a.roles().Accent; math.Abs(theme.Hue(got)-theme.Hue(core.RGB(0xe01b24))) > 4 {
		t.Fatalf("shown accent %#08x does not follow the dragged red", uint32(got))
	}
	a.setAccentColor(config.CustomAccent(0xe01b24))
	if got := ps.Get().Accent; got != "#e01b24" {
		t.Fatalf("accent = %q after choosing red", got)
	}
}

func TestImportAndRemoveColorScheme(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	mocha := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
	var b strings.Builder
	b.WriteString("name: Harbor\ndark:\n")
	for s, slot := range []string{"rosewater", "flamingo", "pink", "mauve", "red", "maroon", "peach", "yellow", "green", "teal", "sky", "sapphire", "blue", "lavender", "text", "subtext1", "subtext0", "overlay2", "overlay1", "overlay0", "surface2", "surface1", "surface0", "base", "mantle", "crust"} {
		fmt.Fprintf(&b, "  %s: \"#%06x\"\n", slot, uint32(mocha[s])>>8)
	}
	path := filepath.Join(t.TempDir(), "harbor.yaml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	vs, err := a.importSchemeFile(core.File{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	a.setScheme(true, vs[0].ID)
	app.Advance(0)
	if len(app.QueryMounted("id:scheme-card-harbor")) == 0 {
		t.Fatal("the imported scheme has no card")
	}
	if a.variant(true).ID != "custom-harbor-dark" {
		t.Fatalf("dark variant = %q", a.variant(true).ID)
	}
	if _, err := os.Stat(filepath.Join(dir, "schemes", "harbor"+theme.SchemeFileExt)); err != nil {
		t.Fatalf("imported scheme not stored with %s: %v", theme.SchemeFileExt, err)
	}
	// A fresh start finds it again.
	if got := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest()).loadSchemes().Lookup("custom-harbor-dark", true); got.Family != "Harbor" {
		t.Fatalf("reloaded registry has no Harbor: %+v", got.ID)
	}

	// Custom card preview and label align vertically with built-in cards on the same row.
	builtInCard := app.Find("id:scheme-card-graphite")
	customCard := app.Find("id:scheme-card-harbor")
	if builtInCard.Bounds().Origin.Y != customCard.Bounds().Origin.Y {
		t.Fatalf("card preview Y mismatch: builtIn=%v custom=%v", builtInCard.Bounds().Origin.Y, customCard.Bounds().Origin.Y)
	}
	builtInLabel := app.Find("text:Graphite")
	customLabel := app.Find("text:Harbor")
	if builtInLabel.Bounds().Origin.Y != customLabel.Bounds().Origin.Y {
		t.Fatalf("card label Y mismatch: builtIn=%v custom=%v", builtInLabel.Bounds().Origin.Y, customLabel.Bounds().Origin.Y)
	}

	app.Press("id:scheme-remove-harbor")
	app.Advance(0)
	if len(app.QueryMounted("id:scheme-card-harbor")) != 0 || ps.Get().DarkScheme != "" {
		t.Fatalf("Harbor stayed after removing it: dark=%q", ps.Get().DarkScheme)
	}
	if _, err := os.Stat(filepath.Join(dir, "schemes", "harbor"+theme.SchemeFileExt)); !os.IsNotExist(err) {
		t.Fatalf("removed scheme file still exists: %v", err)
	}
}

func TestSaveExampleColorScheme(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	if len(app.QueryMounted("id:scheme-import-hint")) == 0 || len(app.QueryMounted("id:scheme-import-example")) == 0 {
		t.Fatal("scheme example hint or link is not mounted")
	}

	out := filepath.Join(t.TempDir(), "example"+theme.SchemeFileExt)
	var suggested string
	app.SaveFile = func(r nsgotest.FileSave) string {
		suggested = r.Name
		return out
	}
	app.Press("id:scheme-import-example")
	app.Advance(0)

	if suggested != "example"+theme.SchemeFileExt {
		t.Fatalf("suggested name = %q, want %q", suggested, "example"+theme.SchemeFileExt)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(assets.SchemeExample) {
		t.Fatal("saved example file differs from embedded asset")
	}
	if vs, err := theme.ParseFile(got); err != nil || len(vs) != 2 {
		t.Fatalf("saved example did not parse into light and dark variants: vs=%d err=%v", len(vs), err)
	}
}

func TestSchemeContextMenuExportAndShare(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	st := loggedInStoreForI18nTest()
	rid := id.RoomID("!share:example.org")
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Design"}
	})
	a := NewApp(config.Dirs{Config: dir}, ps, st)
	a.forwardSendableFn = func(_ context.Context, roomID id.RoomID, _ []string) bool {
		return roomID == rid
	}
	var sentTo id.RoomID
	var sentFile *shareFileRequest
	a.sendSharedFileFn = func(_ context.Context, to id.RoomID, file *shareFileRequest) error {
		sentTo = to
		sentFile = file
		return nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	// Select Catppuccin Macchiato and export it via context menu.
	a.setScheme(true, "catppuccin-macchiato")
	app.Advance(0)
	exportPath := filepath.Join(t.TempDir(), "exported"+theme.SchemeFileExt)
	var suggested string
	app.SaveFile = func(r nsgotest.FileSave) string {
		suggested = r.Name
		return exportPath
	}
	app.RightClick("id:scheme-card-catppuccin")
	app.Advance(0)
	app.Press("role:menu >> label:Export Scheme…")
	app.Advance(0)

	if suggested != "catppuccin"+theme.SchemeFileExt {
		t.Fatalf("exported name = %q, want %q", suggested, "catppuccin"+theme.SchemeFileExt)
	}
	exported, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	vs, err := theme.ParseFile(exported)
	if err != nil || len(vs) != 4 {
		t.Fatalf("exported scheme did not parse into full Catppuccin family: vs=%d err=%v", len(vs), err)
	}
	if vs[0].Family != "Catppuccin" {
		t.Fatalf("exported family = %q, want Catppuccin", vs[0].Family)
	}
	if vs[1].ID != "catppuccin-macchiato" || vs[1].Ramp != theme.Builtin.Lookup("catppuccin-macchiato", true).Ramp || vs[3].Ramp != theme.Builtin.Lookup("catppuccin-latte", false).Ramp {
		t.Fatal("exported Catppuccin family variants mismatch")
	}

	// Share an imported scheme to chat via context menu.
	mocha := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
	data, err := theme.FormatFile("Harbor", nil, &mocha)
	if err != nil {
		t.Fatal(err)
	}
	hPath := filepath.Join(t.TempDir(), "harbor"+theme.SchemeFileExt)
	if err := os.WriteFile(hPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.importSchemeFile(core.File{Path: hPath}); err != nil {
		t.Fatal(err)
	}
	app.Advance(0)

	app.RightClick("id:scheme-card-harbor")
	app.Advance(0)
	app.Press("role:menu >> label:Share to Chat…")
	app.WaitFor("text:Share Color Scheme", 2*time.Second)
	app.WaitFor("id:forward-room-list >> text:Design", 2*time.Second)
	app.Press("id:forward-room-list >> text:Design")
	app.Advance(0)
	app.Press(`text:"Send"`)
	app.WaitFor("text:Sent to Design", 2*time.Second)

	if sentTo != rid || sentFile == nil || sentFile.Name != "harbor"+theme.SchemeFileExt {
		t.Fatalf("shared = (%q, %+v), want (%q, harbor%s)", sentTo, sentFile, rid, theme.SchemeFileExt)
	}
	if sharedVs, err := theme.ParseFile(sentFile.Data); err != nil || len(sharedVs) != 1 || sharedVs[0].Family != "Harbor" {
		t.Fatalf("shared payload parse = %+v, err=%v", sharedVs, err)
	}
}

func TestImportSchemeFromChatAttachment(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	st := loggedInStoreForI18nTest()
	rid := id.RoomID("!themes:example.org")
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Themes"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$plain",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			MsgType:       string(event.MsgFile),
			Body:          "notes.pdf",
			MediaFilename: "notes.pdf",
			MediaMXC:      "mxc://example.org/notes",
			Timestamp:     t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$theme1",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			MsgType:       string(event.MsgFile),
			Body:          "harbor.crychic_theme.yaml",
			MediaFilename: "harbor.crychic_theme.yaml",
			MediaMXC:      "mxc://example.org/harbor",
			MediaSize:     2048,
			Timestamp:     t0.Add(time.Minute),
		})
	})

	mocha := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
	formatted, err := theme.FormatFile("Harbor", nil, &mocha)
	if err != nil {
		t.Fatal(err)
	}
	rawWithComment := append(append([]byte(nil), formatted...), "\n# untrusted comment\n"...)

	a := NewApp(config.Dirs{Config: dir}, ps, st)
	a.SetInitialRoom(rid)
	var gotMaxBytes int64
	a.fetchSchemeBytesFn = func(_ context.Context, mxc id.ContentURIString, _ *event.EncryptedFileInfo, maxBytes int64) ([]byte, error) {
		gotMaxBytes = maxBytes
		if mxc == "mxc://example.org/harbor" {
			return rawWithComment, nil
		}
		return nil, media.ErrMediaTooLarge
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)

	btns := app.QueryMounted(`label:"Import Scheme"`)
	if len(btns) != 1 {
		t.Fatalf("Import Scheme button count = %d, want 1 (only on .crychic_theme.yaml)", len(btns))
	}

	// Context menu on the theme file also exposes Import Scheme.
	app.RightClick("text:harbor.crychic_theme.yaml")
	app.Advance(0)
	if len(app.QueryMounted(`role:menu >> label:"Import Scheme"`)) != 1 {
		t.Fatal("expected Import Scheme item in context menu for .crychic_theme.yaml")
	}
	app.Key("escape")
	app.Advance(0)

	app.Press(`label:"Import Scheme"`)
	app.WaitFor("text:Imported Harbor", 2*time.Second)

	if gotMaxBytes != maxSchemeFileBytes {
		t.Fatalf("fetch maxBytes = %d, want %d", gotMaxBytes, maxSchemeFileBytes)
	}
	if ps.Get().DarkScheme != "custom-harbor-dark" {
		t.Fatalf("DarkScheme = %q, want custom-harbor-dark", ps.Get().DarkScheme)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "schemes", "harbor"+theme.SchemeFileExt))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "untrusted comment") {
		t.Fatal("saved scheme kept raw untrusted comment instead of canonical YAML")
	}
}

func TestImportSchemeLowContrastWarnsAndDoesNotApply(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	st := loggedInStoreForI18nTest()
	rid := id.RoomID("!themes:example.org")
	t0 := time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Themes"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$low",
			RoomID:        rid,
			Sender:        "@bob:example.org",
			SenderName:    "Bob",
			MsgType:       string(event.MsgFile),
			Body:          "low.crychic_theme.yaml",
			MediaFilename: "low.crychic_theme.yaml",
			MediaMXC:      "mxc://example.org/low",
			MediaSize:     2048,
			Timestamp:     t0,
		})
	})

	unreadable := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
	unreadable[theme.Text] = unreadable[theme.Base]
	lowYAML, err := theme.FormatFile("Unreadable", nil, &unreadable)
	if err != nil {
		t.Fatal(err)
	}

	a := NewApp(config.Dirs{Config: dir}, ps, st)
	a.SetInitialRoom(rid)
	a.fetchSchemeBytesFn = func(_ context.Context, _ id.ContentURIString, _ *event.EncryptedFileInfo, _ int64) ([]byte, error) {
		return lowYAML, nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)

	app.Press(`label:"Import Scheme"`)
	app.WaitFor(`text:"Imported Unreadable, but its contrast is too low to apply automatically"`, 2*time.Second)

	if ps.Get().DarkScheme != "" {
		t.Fatalf("low-contrast scheme auto-applied: DarkScheme = %q", ps.Get().DarkScheme)
	}
	if got := a.schemes.Get().Lookup("custom-unreadable-dark", true); got.Family != "Unreadable" {
		t.Fatalf("low-contrast scheme was not saved: %+v", got.ID)
	}
}

func TestImportSchemeFromChatRejectsOversized(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	st := loggedInStoreForI18nTest()
	rid := id.RoomID("!themes:example.org")
	t0 := time.Date(2026, 12, 15, 11, 5, 0, 0, time.UTC)
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Themes"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$big",
			RoomID:        rid,
			Sender:        "@bob:example.org",
			SenderName:    "Bob",
			MsgType:       string(event.MsgFile),
			Body:          "big.crychic_theme.yaml",
			MediaFilename: "big.crychic_theme.yaml",
			MediaMXC:      "mxc://example.org/big",
			MediaSize:     maxSchemeFileBytes + 1,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{Config: dir}, ps, st)
	a.SetInitialRoom(rid)
	fetches := 0
	a.fetchSchemeBytesFn = func(_ context.Context, _ id.ContentURIString, _ *event.EncryptedFileInfo, _ int64) ([]byte, error) {
		fetches++
		return nil, media.ErrMediaTooLarge
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)

	app.Press(`label:"Import Scheme"`)
	app.WaitFor(`text:"This file is not a color scheme"`, 2*time.Second)
	if fetches != 0 {
		t.Fatalf("oversized MediaSize triggered %d fetches, want 0", fetches)
	}
}

func TestRolesForDistinguishesTailAndOverrides(t *testing.T) {
	base := theme.Builtin.Lookup("catppuccin-mocha", true)
	soft := base
	soft.Soft = []core.Color{core.RGB(0x111111), core.RGB(0x121212), core.RGB(0x131313)}
	withCard := base
	withCard.Overrides.Set(theme.RoleCard, core.RGB(0x223344))

	rBase := RolesFor(base, theme.Look{Contrast: config.ContrastSoft})
	rSoft := RolesFor(soft, theme.Look{Contrast: config.ContrastSoft})
	rCard := RolesFor(withCard, theme.Look{Contrast: config.ContrastSoft})

	if rSoft.View != core.RGB(0x111111) || rSoft.View == rBase.View {
		t.Fatalf("RolesFor cached base instead of custom Soft tail: base=%#08x soft=%#08x", uint32(rBase.View), uint32(rSoft.View))
	}
	if rCard.Card != core.RGB(0x223344) || rCard.Card == rBase.Card {
		t.Fatalf("RolesFor cached base instead of RoleOverrides: base=%#08x card=%#08x", uint32(rBase.Card), uint32(rCard.Card))
	}
}

func TestCustomBuiltinOverrideCoexistenceAndRevert(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)
	a.openSettingsTab("interface")
	app.Advance(0)

	builtinCard := a.roles().Card
	patch := `
name: Catppuccin
variants:
  - flavor: Mocha
    dark: true
    colors:
      blue: "#ff6600"
    roles:
      card: "#191c2b"
  - flavor: Espresso
    dark: true
    inherit: catppuccin-mocha
    colors:
      base: "#12131c"
`
	vs, err := a.importSchemeBytes([]byte(patch))
	if err != nil {
		t.Fatal(err)
	}
	a.applyImportedScheme(a.chatRootScope(), vs, true)
	app.Advance(0)

	if a.variant(true).ID != "catppuccin-mocha" || !a.variant(true).Custom {
		t.Fatalf("overridden variant = %+v", a.variant(true))
	}
	if a.roles().Card != core.RGB(0x191c2b) {
		t.Fatalf("Card = %#08x, want #191c2bff", uint32(a.roles().Card))
	}
	if got := a.schemes.Get().Lookup("catppuccin-macchiato", true); got.Custom {
		t.Fatal("unmentioned Macchiato variant was marked custom")
	}
	if len(app.QueryMounted("id:scheme-remove-catppuccin")) == 0 {
		t.Fatal("remove button missing for overridden built-in family")
	}
	if len(app.QueryMounted("id:scheme-variant-catppuccin")) == 0 {
		t.Fatal("variant dropdown missing when custom override coexists with multi-variant family")
	}
	app.Press("id:scheme-variant-catppuccin")
	app.Advance(0)
	if len(app.QueryMounted("text:Espresso")) == 0 {
		t.Fatal("custom Espresso flavor missing from Catppuccin variant menu")
	}
	app.Key("escape")
	app.Advance(0)

	// Removing the override reverts Catppuccin Mocha to built-in in place.
	app.Press("id:scheme-remove-catppuccin")
	app.Advance(0)
	if a.variant(true).ID != "catppuccin-mocha" || a.variant(true).Custom {
		t.Fatalf("after remove, variant = %+v, want built-in catppuccin-mocha", a.variant(true))
	}
	if a.roles().Card != builtinCard {
		t.Fatalf("after remove, Card = %#08x, want built-in %#08x", uint32(a.roles().Card), uint32(builtinCard))
	}
}

func TestImportSchemeMergesAppearancesForSameFamily(t *testing.T) {
	dir := t.TempDir()
	ps := configtest.PrefsStore(t, dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	latte := theme.Builtin.Lookup("catppuccin-latte", false).Ramp
	mocha := theme.Builtin.Lookup("catppuccin-mocha", true).Ramp
	darkYAML, err := theme.FormatFile("Harbor", nil, &mocha)
	if err != nil {
		t.Fatal(err)
	}
	lightYAML, err := theme.FormatFile("Harbor", &latte, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.importSchemeBytes(darkYAML); err != nil {
		t.Fatal(err)
	}
	if _, err := a.importSchemeBytes(lightYAML); err != nil {
		t.Fatal(err)
	}

	reloaded := a.loadSchemes()
	if got := reloaded.Lookup("custom-harbor-dark", true); got.Family != "Harbor" {
		t.Fatalf("dark Harbor lost after importing light Harbor: %+v", got.ID)
	}
	if got := reloaded.Lookup("custom-harbor-light", false); got.Family != "Harbor" {
		t.Fatalf("light Harbor missing after merge: %+v", got.ID)
	}
}

func TestAndroidSystemDynamicSchemeDefaultAndAMOLED(t *testing.T) {
	dc := core.DynamicColors{
		Light: core.ColorScheme{
			Primary:                 core.RGB(0x3a6a4c),
			OnPrimary:               core.RGB(0xffffff),
			Surface:                 core.RGB(0xf7fbf5),
			OnSurface:               core.RGB(0x181d19),
			OnSurfaceVariant:        core.RGB(0x414942),
			SurfaceContainerLowest:  core.RGB(0xffffff),
			SurfaceContainerLow:     core.RGB(0xf1f5ef),
			SurfaceContainer:        core.RGB(0xebefe9),
			SurfaceContainerHigh:    core.RGB(0xe5eae3),
			SurfaceContainerHighest: core.RGB(0xe0e4de),
			Outline:                 core.RGB(0x717971),
			OutlineVariant:          core.RGB(0xc1c9c0),
		},
		Dark: core.ColorScheme{
			Primary:                 core.RGB(0x9fd4b0),
			OnPrimary:               core.RGB(0x063820),
			Surface:                 core.RGB(0x101511),
			OnSurface:               core.RGB(0xe0e4de),
			OnSurfaceVariant:        core.RGB(0xc1c9c0),
			SurfaceContainerLowest:  core.RGB(0x0b0f0c),
			SurfaceContainerLow:     core.RGB(0x181d19),
			SurfaceContainer:        core.RGB(0x1c211d),
			SurfaceContainerHigh:    core.RGB(0x272b27),
			SurfaceContainerHighest: core.RGB(0x313632),
			Outline:                 core.RGB(0x8b938b),
			OutlineVariant:          core.RGB(0x414942),
		},
	}

	env := core.Environment{
		OS:            core.OSAndroid,
		Idiom:         core.IdiomPhone,
		Dark:          true,
		Locale:        "en-US",
		DynamicColors: &dc,
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(env))
	app.Settle()

	if got := a.variant(true); got.ID != theme.SystemDarkID {
		t.Fatalf("Android default dark scheme = %q, want %q", got.ID, theme.SystemDarkID)
	}
	if got := a.variant(false); got.ID != theme.SystemLightID {
		t.Fatalf("Android default light scheme = %q, want %q", got.ID, theme.SystemLightID)
	}
	if got := a.roles().Accent; got != dc.Dark.Primary {
		t.Fatalf("Android default accent = %x, want %x", got, dc.Dark.Primary)
	}

	// Switch dark flavor to AMOLED.
	a.setScheme(true, theme.SystemAMOLEDID)
	app.Settle()
	if got := a.roles().View; got != core.RGB(0x000000) {
		t.Fatalf("AMOLED View = %x, want pure black", got)
	}

	// Live wallpaper update refreshes the active roles.
	updated := dc
	updated.Dark.Primary = core.RGB(0xd0bcff)
	app.SetDynamicColors(&updated)
	app.Settle()
	if got := a.roles().Accent; got != updated.Dark.Primary {
		t.Fatalf("accent after dynamic color update = %x, want %x", got, updated.Dark.Primary)
	}

	// Non-Android ignores DynamicColors and does not expose System scheme.
	linuxEnv := core.Environment{OS: core.OSLinux, Dark: true, Locale: "en-US", DynamicColors: &dc}
	aLinux := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	appLinux := nsgotest.Start(t, aLinux.Root, nsgotest.Size(1100, 720), nsgotest.Environment(linuxEnv))
	appLinux.Settle()
	if got := aLinux.variant(true); got.Family == theme.SystemFamily {
		t.Fatalf("Linux should not expose System dynamic scheme, got %+v", got)
	}
}

func assertPaletteMatchesRoles(t *testing.T, label string, got core.Palette, want theme.Roles) {
	t.Helper()

	native := []struct {
		name      string
		got, want core.Color
	}{
		{"Background", got.Background, want.View},
		{"Surface", got.Surface, want.Card},
		{"SurfaceHover", got.SurfaceHover, want.Hover},
		{"SurfacePressed", got.SurfacePressed, want.Active},
		{"Text", got.Text, want.Text},
		{"TextMuted", got.TextMuted, want.TextMuted},
		{"Border", got.Border, want.Border},
		{"Accent", got.Accent, want.Accent},
		{"AccentHover", got.AccentHover, want.AccentHover},
		{"AccentPressed", got.AccentPressed, want.AccentPressed},
		{"AccentText", got.AccentText, want.OnAccent},
		{"Danger", got.Danger, want.Danger},
		{"Warning", got.Warning, want.Warning},
		{"Success", got.Success, want.Success},
		{"Selection", got.Selection, want.Selection},
		{"Focus", got.Focus, want.Focus},
		{"Scrollbar", got.Scrollbar, want.TextSubtle},
	}
	for _, f := range native {
		if f.got != f.want {
			t.Errorf("%s: Palette.%s = %#08x, want %#08x", label, f.name, uint32(f.got), uint32(f.want))
		}
	}

	for _, b := range theme.PaletteBridges {
		expected := want.Color(b.Slot)
		if b.Field != nil {
			if c := *b.Field(&got); c != expected {
				t.Errorf("%s: bridged field for %s = %#08x, want %#08x", label, theme.RoleSlotName(b.Slot), uint32(c), uint32(expected))
			}
		}
		for _, name := range b.Colors {
			c, ok := got.Color(name)
			if !ok || c != expected {
				t.Errorf("%s: Palette.Color(%q) for %s = (%#08x, %v), want (%#08x, true)",
					label, name, theme.RoleSlotName(b.Slot), uint32(c), ok, uint32(expected))
			}
		}
	}

	for _, extra := range []struct {
		name string
		want core.Color
	}{
		{"inset", want.Hover.Over(want.Card)},
		{"knob", core.RGB(0xffffff)},
	} {
		c, ok := got.Color(extra.name)
		if !ok || c != extra.want {
			t.Errorf("%s: Palette.Color(%q) = (%#08x, %v), want (%#08x, true)",
				label, extra.name, uint32(c), ok, uint32(extra.want))
		}
	}
}

func TestPaletteForMatchesBridgedSlotsAcrossSwitches(t *testing.T) {
	if got, want := paletteFor(nil), core.DefaultTheme().Dark; got.Background != want.Background || got.Accent != want.Accent {
		t.Fatalf("paletteFor(nil) = (%#08x, %#08x), want DefaultTheme().Dark (%#08x, %#08x)",
			uint32(got.Background), uint32(got.Accent), uint32(want.Background), uint32(want.Accent))
	}

	prefs := config.DefaultPreferences()
	prefs.Appearance = config.AppearanceSystem
	prefs.LightScheme, prefs.DarkScheme = "nord-light", "nord"
	prefs.Accent = config.AccentGreen

	ps := config.NewPrefsStore(nil, prefs)
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 700), nsgotest.Environment(core.Environment{Dark: false}))
	app.Settle()

	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()

	nordLight := schemeRoles("Nord", false, config.AccentGreen)
	assertPaletteMatchesRoles(t, "initial light", paletteFor(rcx), nordLight)
	assertPaletteMatchesRoles(t, "App.palette light", a.palette(rcx), nordLight)
	assertPaletteMatchesRoles(t, "App.palette nil-scope fallback", a.palette(nil), nordLight)

	app.SetEnvironment(core.Environment{Dark: true})
	app.Settle()
	nordDark := schemeRoles("Nord", true, config.AccentGreen)
	assertPaletteMatchesRoles(t, "env dark", paletteFor(rcx), nordDark)
	assertPaletteMatchesRoles(t, "App.palette dark", a.palette(rcx), nordDark)

	a.setScheme(true, "rose-pine")
	a.setAccentColor(config.AccentMauve)
	a.setContrast(config.ContrastHard)
	app.Settle()
	rosePineDark := RolesFor(theme.Builtin.Lookup("rose-pine", true), theme.Look{
		Contrast: config.ContrastHard,
		Accent:   config.AccentMauve,
	})
	assertPaletteMatchesRoles(t, "rose-pine dark hard mauve", paletteFor(rcx), rosePineDark)

	a.toggleTheme(rcx)
	a.setScheme(false, "rose-pine-dawn")
	app.Settle()
	rosePineLight := RolesFor(theme.Builtin.Lookup("rose-pine-dawn", false), theme.Look{
		Contrast: config.ContrastHard,
		Accent:   config.AccentMauve,
	})
	assertPaletteMatchesRoles(t, "rose-pine-dawn light hard mauve", paletteFor(rcx), rosePineLight)

	a.setAppearance(config.AppearanceDark)
	a.setScheme(true, "tokyo-night-storm")
	app.Settle()
	tokyoDark := RolesFor(theme.Builtin.Lookup("tokyo-night-storm", true), theme.Look{
		Contrast: config.ContrastHard,
		Accent:   config.AccentMauve,
	})
	assertPaletteMatchesRoles(t, "tokyo-night-storm dark", paletteFor(rcx), tokyoDark)
}

func TestPaletteForReactsToScopeThemeAndAppearance(t *testing.T) {
	lightA := theme.Builtin.Lookup("catppuccin-latte", false)
	darkA := theme.Builtin.Lookup("catppuccin-mocha", true)
	darkA.Overrides.Set(theme.RoleCard, core.RGB(0x191c2b))
	darkA.Overrides.Set(theme.RoleField, core.RGB(0x121420))
	darkA.Overrides.Set(theme.RoleHairline, core.RGBA(0x8899aa, 0.25))

	lightB := theme.Builtin.Lookup("gruvbox-light", false)
	darkB := theme.Builtin.Lookup("gruvbox-dark", true)

	lookA := theme.Look{Accent: config.AccentTeal}
	lookB := theme.Look{Contrast: config.ContrastSoft, Accent: config.AccentPeach}

	var (
		rootCx   *core.Scope
		observed core.Palette
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootCx = cx
		cx.SetTheme(BuildThemeFor(lightA, darkA, lookA))
		cx.SetAppearance(core.AppearanceLight)
		return core.View{
			StyleFunc: func() core.Style {
				p := paletteFor(cx)
				observed = p
				return core.Style{
					Width:      core.Pt(20),
					Height:     core.Pt(20),
					Background: p.Background,
				}
			},
		}
	}, nsgotest.Size(200, 200))
	app.Settle()

	assertPaletteMatchesRoles(t, "scope light A", observed, theme.Derive(lightA, lookA))

	app.Post(func() { rootCx.SetAppearance(core.AppearanceDark) })
	app.Settle()
	assertPaletteMatchesRoles(t, "scope dark A with overrides", observed, theme.Derive(darkA, lookA))

	app.Post(func() { rootCx.SetTheme(BuildThemeFor(lightB, darkB, lookB)) })
	app.Settle()
	assertPaletteMatchesRoles(t, "scope dark B", observed, theme.Derive(darkB, lookB))

	app.Post(func() { rootCx.SetAppearance(core.AppearanceLight) })
	app.Settle()
	assertPaletteMatchesRoles(t, "scope light B", observed, theme.Derive(lightB, lookB))
}
