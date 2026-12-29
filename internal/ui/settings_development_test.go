// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"runtime/debug"
	"testing"
	"time"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/memstat"
	"crychic/internal/netfault"
)

func TestDeveloperResetRestoresDefaults(t *testing.T) {
	oldLevel := zerolog.GlobalLevel()
	t.Cleanup(func() {
		zerolog.SetGlobalLevel(oldLevel)
		netfault.Set(netfault.Config{})
		applyGoMemoryLimit(false, 0)
	})
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))

	a.setShowProperties(true)
	a.setLogLevel(zerolog.DebugLevel)
	a.setNetFault(netfault.Config{Connection: netfault.ConnectionSlow})
	a.setMemoryLimitEnabled(true)
	a.setMemoryLimitMB(256)
	a.setMediaMemory(64, 1024)

	a.openSettingsTab("development")
	app.Settle()
	if app.Find("id:settings-dev-reset").Props.Disabled {
		t.Fatal("reset disabled with modified development settings")
	}

	app.Press("id:settings-dev-reset")
	app.Settle()
	defaults := config.DefaultPreferences()
	if a.showProperties.GetUntracked() != defaults.ShowProperties {
		t.Fatal("show properties was not reset")
	}
	if got := a.logLevel.GetUntracked(); got != zerolog.InfoLevel || zerolog.GlobalLevel() != zerolog.InfoLevel {
		t.Fatalf("log level = %v (global %v), want info", got, zerolog.GlobalLevel())
	}
	if got := a.netFault.GetUntracked(); !got.Off() || !netfault.Get().Off() {
		t.Fatalf("simulation = %+v (store %+v), want off", got, netfault.Get())
	}
	if a.memoryLimitEnabled.GetUntracked() || a.memoryLimitMB.GetUntracked() != defaults.MemoryLimitMB {
		t.Fatalf("memory limit = enabled:%v limit:%d, want defaults", a.memoryLimitEnabled.GetUntracked(), a.memoryLimitMB.GetUntracked())
	}
	if a.memoryCacheMB.GetUntracked() != defaults.MemoryCacheMB || a.memoryCacheItems.GetUntracked() != defaults.MemoryCacheItems {
		t.Fatalf("media memory = %d MB / %d items, want %d / %d", a.memoryCacheMB.GetUntracked(), a.memoryCacheItems.GetUntracked(), defaults.MemoryCacheMB, defaults.MemoryCacheItems)
	}
	if got := debug.SetMemoryLimit(-1); got != defaultGoMemoryLimit {
		t.Fatalf("runtime memory limit = %d, want %d", got, defaultGoMemoryLimit)
	}
	requireTexts(t, app, "2 GB")
	if !app.Find("id:settings-dev-reset").Props.Disabled {
		t.Fatal("reset still enabled after restoring defaults")
	}
	a.openSettingsTab("about")
	app.Settle()
	if got := a.memoryLimitMB.GetUntracked(); got != defaults.MemoryLimitMB {
		t.Fatalf("memory limit reverted after leaving tab = %d, want %d", got, defaults.MemoryLimitMB)
	}
	a.prefsStore.Flush()
	got := configtest.LoadPreferences(t, dir)
	if got.ShowProperties || got.LogLevel != "" || got.MemoryLimitEnabled ||
		got.MemoryLimitMB != defaults.MemoryLimitMB || got.MemoryCacheMB != defaults.MemoryCacheMB || got.MemoryCacheItems != defaults.MemoryCacheItems {
		t.Fatalf("saved development settings not reset: %+v", got)
	}
}

func TestDeveloperCopiesAccessToken(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, developerPrefs()), loggedInStoreForI18nTest())
	a.accessTokenFn = func() string { return "syt_current_access_token" }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))

	a.openSettingsTab("development")
	app.Settle()
	requireTexts(t, app, "Access Token", "Copy this account's Matrix access token. Anyone who gets it can access your data, so use with caution.")

	app.Press("id:settings-dev-access-token")
	app.Settle()
	if got := app.Clipboard; got != "syt_current_access_token" {
		t.Fatalf("clipboard = %q, want access token", got)
	}
	if got := a.toastText.GetUntracked(); got != "Access token copied" {
		t.Fatalf("toast = %q, want access token copied", got)
	}
}

func TestDeveloperSimulationControls(t *testing.T) {
	t.Cleanup(func() { netfault.Set(netfault.Config{}) })
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("development")
	app.Settle()
	if app.Exists("text:Simulating network faults") {
		t.Fatal("simulation banner shown with no simulation")
	}

	app.Press(`text:"Simulate Poor Connection"`)
	app.Settle()
	app.Press(`role:menu >> label:"Slow (3G)"`)
	app.Settle()
	if got := netfault.Get(); got.Connection != netfault.ConnectionSlow || got.Server != netfault.ServerOff {
		t.Fatalf("simulation after choosing slow = %+v", got)
	}
	if got := a.netFault.Get(); got.Connection != netfault.ConnectionSlow {
		t.Fatalf("app simulation = %+v", got)
	}
	app.Find("text:Simulating network faults")

	app.Press(`text:"Simulate Poor Server"`)
	app.Settle()
	app.Press(`role:menu >> label:"Rate limited (429)"`)
	app.Settle()
	if got := netfault.Get(); got.Server != netfault.ServerRateLimited {
		t.Fatalf("simulation after choosing rate limited = %+v", got)
	}

	app.Press(`text:"Simulate Poor Server"`)
	app.Settle()
	app.Press(`role:menu >> label:Off`)
	app.Settle()
	if got := netfault.Get(); got.Server != netfault.ServerOff || got.Connection != netfault.ConnectionSlow {
		t.Fatalf("simulation after turning the server fault off = %+v", got)
	}

	app.Press(`text:"Simulate Poor Connection"`)
	app.Settle()
	app.Press(`role:menu >> label:Off`)
	app.Settle()
	if !netfault.Get().Off() {
		t.Fatalf("simulation still active: %+v", netfault.Get())
	}
	if app.Exists("text:Simulating network faults") {
		t.Fatal("simulation banner still shown after turning the simulation off")
	}
}

func TestSimulationBannerClearsSafeArea(t *testing.T) {
	t.Cleanup(func() { netfault.Set(netfault.Config{}) })
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSAndroid}))
	app.Post(func() { a.setNetFault(netfault.Config{Connection: netfault.ConnectionSlow}) })
	app.Settle()
	top := func() core.Points { return app.Find("text:Simulating network faults").WindowFrame().Origin.Y }
	before := top()
	app.SetEnvironment(core.Environment{Locale: "en-US", OS: core.OSAndroid, SafeArea: core.Edges{Top: 62}})
	app.Settle()
	if got := top() - before; got != 62 {
		t.Fatalf("banner moved down by %v, want it to clear the safe area by 62", got)
	}
}

func TestDeveloperMouseAsTouch(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop, CanUseMouseAsTouch: true}))

	a.openSettingsTab("development")
	app.Settle()
	if app.Exists("text:Mouse acts as touch") {
		t.Fatal("touch banner shown with the mouse a mouse")
	}
	app.Press(`label:"Treat Mouse as Touch"`)
	app.Settle()
	if !app.MouseAsTouch {
		t.Fatal("the platform was not asked to make the mouse a touch")
	}
	root := a.chatRootScope()
	if !core.Untracked(root, func() bool { return touchInput(root) }) {
		t.Fatal("input is not touch while the mouse acts as touch")
	}
	app.Find("text:Mouse acts as touch")
	if app.Find("id:settings-dev-reset").Props.Disabled {
		t.Fatal("reset disabled while the mouse acts as touch")
	}

	app.Press("id:settings-dev-reset")
	app.Settle()
	if app.MouseAsTouch {
		t.Fatal("reset left the mouse a touch")
	}
	if core.Untracked(root, func() bool { return touchInput(root) }) {
		t.Fatal("input is still touch after the reset")
	}
	if app.Exists("text:Mouse acts as touch") {
		t.Fatal("touch banner still shown after the reset")
	}
}

func TestDeveloperMouseAsTouchHiddenWhereUnsupported(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	a.openSettingsTab("development")
	app.Settle()
	if app.Exists(`text:"Treat Mouse as Touch"`) {
		t.Fatal("mouse-as-touch switch shown where the platform cannot")
	}
}

func TestDeveloperMemoryLimitControls(t *testing.T) {
	t.Cleanup(func() { applyGoMemoryLimit(false, 0) })
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))

	a.openSettingsTab("development")
	app.Settle()
	requireTexts(t, app, "Memory", "Enable Go Heap Limit", "Set Go Heap Limit", "Media Cache Size Limit", "Media Cache Item Limit")
	if !app.Find("id:settings-memory-limit").Props.Disabled {
		t.Fatal("memory limit slider enabled before the switch")
	}
	if got := debug.SetMemoryLimit(-1); got != defaultGoMemoryLimit {
		t.Fatalf("runtime memory limit = %d before enabling, want %d", got, defaultGoMemoryLimit)
	}

	sizeRadios := func() []*nsgotest.View {
		return app.Query("label:Media Cache Size Limit >> role:radio")
	}
	if radios := sizeRadios(); len(radios) != 4 {
		t.Fatalf("media cache size options = %d, want 4", len(radios))
	}

	app.Press("role:switch Enable Go Heap Limit")
	app.Settle()
	if !a.memoryLimitEnabled.GetUntracked() || a.prefsStore.Get().MemoryLimitEnabled != true {
		t.Fatal("memory limit switch did not enable and save")
	}
	if got := debug.SetMemoryLimit(-1); got != int64(config.DefaultMemoryLimitMB)<<20 {
		t.Fatalf("runtime memory limit = %d, want %d", got, int64(config.DefaultMemoryLimitMB)<<20)
	}
	if app.Find("id:settings-memory-limit").Props.Disabled {
		t.Fatal("memory limit slider still disabled after enabling")
	}
	for _, radio := range sizeRadios() {
		if radio.Props.Disabled {
			t.Fatal("media cache size option disabled with the default memory limit")
		}
	}

	// Dragging to the minimum waits for the slider to settle, applies the Go
	// limit, pins the media cache to a quarter, and disables its options.
	app.Focus("id:settings-memory-limit-thumb")
	app.Key("home")
	app.Settle()
	requireTexts(t, app, "128 MB")
	if got := a.memoryLimitMB.GetUntracked(); got != config.DefaultMemoryLimitMB {
		t.Fatalf("memory limit applied mid-drag: %d", got)
	}
	app.Advance(memoryLimitSettle)
	app.Settle()
	if got := a.memoryLimitMB.GetUntracked(); got != 128 {
		t.Fatalf("memory limit = %d, want 128", got)
	}
	if got := debug.SetMemoryLimit(-1); got != int64(128)<<20 {
		t.Fatalf("runtime memory limit = %d, want %d", got, int64(128)<<20)
	}
	if got := a.memoryCacheMB.GetUntracked(); got != 32 {
		t.Fatalf("in-memory media cache = %d, want 32", got)
	}
	requireTexts(t, app, "32 MB")
	if got := a.prefsStore.Get().MemoryCacheMB; got != 32 {
		t.Fatalf("saved in-memory media cache = %d, want 32", got)
	}
	for _, radio := range sizeRadios() {
		if !radio.Props.Disabled {
			t.Fatal("media cache size option enabled below 256 MB memory limit")
		}
	}

	// Raising the limit to 256 MB re-enables the options and returns the
	// forced cache size to a selectable value.
	app.Focus("id:settings-memory-limit-thumb")
	app.Key("right")
	app.Key("right")
	app.Advance(memoryLimitSettle)
	app.Settle()
	if got := a.memoryLimitMB.GetUntracked(); got != 256 {
		t.Fatalf("memory limit = %d, want 256", got)
	}
	if got := debug.SetMemoryLimit(-1); got != int64(256)<<20 {
		t.Fatalf("runtime memory limit = %d, want %d", got, int64(256)<<20)
	}
	if got := a.memoryCacheMB.GetUntracked(); got != 64 {
		t.Fatalf("in-memory media cache = %d, want 64", got)
	}
	for _, radio := range sizeRadios() {
		if radio.Props.Disabled {
			t.Fatal("media cache size option still disabled at 256 MB memory limit")
		}
	}
	app.Press("label:Media Cache Size Limit >> text:128 MB")
	app.Settle()
	if got := a.memoryCacheMB.GetUntracked(); got != 128 {
		t.Fatalf("selected in-memory media cache = %d, want 128", got)
	}

	app.Press("role:switch Enable Go Heap Limit")
	app.Settle()
	if a.memoryLimitEnabled.GetUntracked() || a.prefsStore.Get().MemoryLimitEnabled {
		t.Fatal("memory limit switch did not disable")
	}
	if got := debug.SetMemoryLimit(-1); got != defaultGoMemoryLimit {
		t.Fatalf("runtime memory limit = %d after disabling, want %d", got, defaultGoMemoryLimit)
	}
	a.prefsStore.Flush()
	if got := configtest.LoadPreferences(t, dir); got.MemoryLimitEnabled || got.MemoryLimitMB != 256 || got.MemoryCacheMB != 128 {
		t.Fatalf("saved memory settings = enabled:%v limit:%d cache:%d", got.MemoryLimitEnabled, got.MemoryLimitMB, got.MemoryCacheMB)
	}
}

func TestDeveloperMemoryVisualization(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux, Idiom: core.IdiomDesktop}))

	a.openSettingsTab("development")
	app.Settle()

	app.Find("id:dev-memory-total")
	app.Find("id:dev-memory-summary")
	app.Find("id:dev-memory-bar")
	app.Find("id:dev-memory-plot")
	if app.Find("id:dev-memory-clear-cache").Props.Disabled {
		t.Fatal("clear cache button disabled while idle")
	}
	if app.Exists("id:dev-memory-details") {
		t.Fatal("memory details expanded by default")
	}

	// Expand details and verify sections appear.
	app.Press("id:dev-memory-details-toggle")
	app.Settle()
	app.Find("id:dev-memory-details")
	requireTexts(t, app, "Go Runtime", "Live heap", "Returned to OS (not in RAM)", "Caches & State")

	// Collapse again.
	app.Press("id:dev-memory-details-toggle")
	app.Settle()
	if app.Exists("id:dev-memory-details") {
		t.Fatal("memory details still visible after collapsing")
	}

	// Trigger Clear Cache (evicts Go L1, UI vector, and platform image caches).
	app.Press("id:dev-memory-clear-cache")
	app.Settle()
	app.Find("text:Media memory cache cleared")
	app.Advance(memoryPostFlushSampleDelay)
	app.Settle()

	// Trigger Free Memory and wait for the background GC + FreeOSMemory pass.
	app.Press("id:dev-memory-free")
	app.Settle()
	app.WaitFor("text:Freed unused memory", 2*time.Second)
	if app.Find("id:dev-memory-free").Props.Disabled {
		t.Fatal("free memory button stayed disabled after finishing")
	}

	// Advance one sample interval to exercise the periodic ticker, then leave the tab.
	app.Advance(memorySampleInterval)
	app.Settle()
	a.openSettingsTab("about")
	app.Settle()
	app.Advance(2 * memorySampleInterval)
	app.Settle()
}

func TestMemoryHistoryFixedLengthAndSteppedCeiling(t *testing.T) {
	const mb = 1 << 20
	h := newMemoryHistory(memstat.Snapshot{
		Breakdown: memstat.Breakdown{Total: 100 * mb},
		Runtime:   memstat.RuntimeMemory{HeapObjects: 40 * mb},
	})
	if len(h.totalMB) != memoryHistoryCap || len(h.heapMB) != memoryHistoryCap {
		t.Fatalf("initial history lengths = (%d, %d), want %d", len(h.totalMB), len(h.heapMB), memoryHistoryCap)
	}
	h = h.withSample(memstat.Snapshot{
		Breakdown: memstat.Breakdown{Total: 105 * mb},
		Runtime:   memstat.RuntimeMemory{HeapObjects: 42 * mb},
	})
	if len(h.totalMB) != memoryHistoryCap || h.totalMB[memoryHistoryCap-1] != 105 || h.totalMB[0] != 100 {
		t.Fatalf("shifted history = len:%d first:%v last:%v", len(h.totalMB), h.totalMB[0], h.totalMB[memoryHistoryCap-1])
	}
	if got := memoryCeilingMB(100, 0); got != 128 {
		t.Fatalf("memoryCeilingMB(100, 0) = %v, want 128", got)
	}
	if got := memoryCeilingMB(105, 0); got != 128 {
		t.Fatalf("memoryCeilingMB(105, 0) = %v, want 128 (stable across minor jitter)", got)
	}
	if got := memoryCeilingMB(140, 256); got != 384 {
		t.Fatalf("memoryCeilingMB(140, 256) = %v, want 384 (includes soft limit headroom)", got)
	}
}

func TestClearingCacheKeepsImageCacheBudget(t *testing.T) {
	dir := t.TempDir()
	prefs := developerPrefs()
	prefs.MemoryCacheMB = 256
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, prefs), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
	a.openSettingsTab("development")
	app.Settle()

	app.Press("id:dev-memory-clear-cache")
	app.Settle()
	if want := int64(256) << 20; app.ImageCacheLimit != want {
		t.Fatalf("image cache limit after clearing = %d, want %d", app.ImageCacheLimit, want)
	}
}

func TestMemoryPressureClearsRebuildableCaches(t *testing.T) {
	dir := t.TempDir()
	a := NewApp(config.Dirs{Config: dir}, configtest.PrefsStore(t, dir, developerPrefs()), loggedInStoreForI18nTest())
	svgDoc := &media.Image{SVG: []byte(testVectorSVG)}
	if a.vectors.parse(svgDoc) == nil {
		t.Fatal("expected SVG doc to parse")
	}
	if !a.vectors.ready(svgDoc) {
		t.Fatal("expected parsed SVG doc in vector cache")
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
	app.SimulateMemoryPressure(core.MemoryPressureWarning)
	app.Settle()
	if a.vectors.ready(svgDoc) {
		t.Fatal("vector cache was not cleared on memory pressure")
	}
}
