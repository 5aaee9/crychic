// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/matrix"
)

func newSettingsNavTestState(t *testing.T, tab string) (*settingsState, *nsgotest.App) {
	t.Helper()
	var s *settingsState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a := &App{modalState: newModalState(cx)}
		a.developerMode = core.NewMemo(cx, func() bool { return true })
		a.openSettingsTab(tab)
		s = newSettingsState(cx, a)
		s.installSubpageNavigation()
		return core.View{}
	})
	app.Settle()
	return s, app
}

func TestSettingsNavPushAndPop(t *testing.T) {
	s, app := newSettingsNavTestState(t, "about")
	s.pushSubpage("licenses")
	s.pushSubpage("licenses")
	s.pushSubpage("devices")
	s.openLicenseDetail(&licenseEntry{title: "Example"})
	app.Settle()
	want := []settingsSubpageRoute{{}, {section: "about", key: "licenses"}, {section: "about", key: "license-detail"}}
	if got := s.subpageNav.Routes(); !slices.Equal(got, want) {
		t.Fatalf("routes after duplicate and off-section pushes = %v, want %v", got, want)
	}
	if !s.popSubpage() || s.currentSubpage() != "licenses" || s.selectedLicense.Get() != nil {
		t.Fatal("popping a license must clear its selection and return to the list")
	}
	if !s.popSubpage() || s.showSettingsSubpage() {
		t.Fatal("popping the list did not return to About")
	}
	if s.popSubpage() {
		t.Fatal("Back at the root was consumed by a subpage")
	}
	if got := s.subpageNav.Routes(); !slices.Equal(got, want[:1]) {
		t.Fatalf("routes at root = %v", got)
	}
}

func TestSettingsNavClearAndSwitchSections(t *testing.T) {
	s, app := newSettingsNavTestState(t, "privacy")
	checkRoot := func(section string) {
		t.Helper()
		app.Settle()
		if s.activeSection() != section || s.subpageNav.Depth() != 0 {
			t.Fatalf("section %q, routes %v, want %q root", s.activeSection(), s.subpageNav.Routes(), section)
		}
		if s.matrixEncryptionOpen.Get() || s.previewPack.Get() != nil || s.selectedLicense.Get() != nil {
			t.Fatalf("subpage state survived returning to %q", section)
		}
	}

	s.matrixEncryptionOpen.Set(true)
	app.Settle()
	if got := s.currentSubpage(); got != subpageMatrixEncryption {
		t.Fatalf("encryption route = %q", got)
	}
	s.selectSection("stickers")
	checkRoot("stickers")
	s.previewPack.Set(&matrix.ImagePackSubscription{Name: "Cats"})
	app.Settle()
	if got := s.currentSubpage(); got != subpagePackPreview {
		t.Fatalf("preview route = %q", got)
	}
	s.previewPack.Set(nil)
	checkRoot("stickers")
	s.previewPack.Set(&matrix.ImagePackSubscription{Name: "Dogs"})
	app.Settle()
	s.app.openSettingsTab("about")
	checkRoot("about")

	s.pushSubpage("licenses")
	s.openLicenseDetail(&licenseEntry{title: "Example"})
	s.clearSubpages()
	checkRoot("about")
}

func TestSettingsNavReselectAndChangeTab(t *testing.T) {
	s, app := newSettingsNavTestState(t, "storage")
	s.pushSubpage("storage-chats")
	if !s.showStorageChats() {
		t.Fatal("cached media chats did not open")
	}
	s.selectSection("storage")
	app.Settle()
	if s.showSettingsSubpage() {
		t.Fatal("selecting the same tab did not pop to its root")
	}
	s.pushSubpage("storage-history-chats")
	if !s.showStorageHistoryChats() {
		t.Fatal("history chats did not open")
	}
	s.selectSection("development")
	app.Settle()
	s.pushSubpage(subpageMediaFormats)
	if !s.showMediaFormats() || s.subpageNav.Depth() != 1 {
		t.Fatalf("routes after changing tabs = %v", s.subpageNav.Routes())
	}
}

func TestSettingsNavNarrowAfterDefaultGeneralPush(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	a.openSettings()
	app.Settle()
	app.Press("id:settings-translation-row")
	app.Settle()
	app.Find("id:translation-enable-row")
	app.Resize(390, 720)
	app.Settle()
	app.Find("id:translation-enable-row")
	app.Key("escape")
	app.Settle()
	app.Find("id:settings-translation-row")
	app.Back()
	app.Settle()
	if !a.settingsOpen.Get() || a.settingsShowPage.Get() || app.Exists("id:settings-translation-row") {
		t.Fatal("Back from General did not return to the section list")
	}
}

func TestSettingsNavPackPreviewRetainsScroll(t *testing.T) {
	var s *settingsState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a := &App{modalState: newModalState(cx)}
		a.openSettingsTab("stickers")
		s = newSettingsState(cx, a)
		s.installSubpageNavigation()
		return s.subpageNav.View(s.settingsNavPage)
	})
	for _, tab := range []string{"subscribed", "discover"} {
		s.stickersTab.Set(tab)
		app.Settle()
		selector := "id:settings-scroll-stickers-" + tab
		scroll := app.Find(selector).ID
		s.previewPack.Set(&matrix.ImagePackSubscription{Name: "Cats"})
		app.Settle()
		app.Find("id:settings-page-pack-preview")
		if !s.back() {
			t.Fatal("Back did not pop the preview")
		}
		app.Settle()
		if app.Find(selector).ID != scroll {
			t.Fatalf("preview replaced the %s scroll view", tab)
		}
	}
}

func TestSettingsNavDesktopSidebarAndBack(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	a.openSettingsTab("translation-service")
	app.Settle()
	app.Find("id:translation-default-provider")
	app.Press(`role:dialog >> text:"Privacy & Security"`)
	app.Settle()
	app.Find("id:settings-scroll-privacy")
	for range 2 {
		app.Press(`text:"Matrix Encryption"`)
		app.Settle()
		app.Find("id:settings-page-matrix-encryption")
		app.Back()
		app.Settle()
		if !a.settingsOpen.Get() || app.Exists("id:settings-page-matrix-encryption") {
			t.Fatal("Back did not return to Privacy & Security")
		}
	}
}

func TestSettingsBackCancelsLoadBeforeLeavingSection(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.openSettingsTab("general")
	app.Settle()
	cancelled := make(chan struct{})
	a.getAccountDataSourceFn = func(ctx context.Context) (*matrix.AccountDataSource, error) {
		select {
		case <-ctx.Done():
			close(cancelled)
		case <-t.Context().Done():
		}
		return nil, ctx.Err()
	}
	a.openAccountDataSource()
	app.Advance(0)
	app.Back()
	app.Settle()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("back left the account data request running")
	}
	if a.hasModal("account-data-source") || !a.settingsShowPage.Get() || !a.settingsOpen.Get() {
		t.Fatal("back should cancel the pending load without leaving General")
	}
	app.Back()
	app.Settle()
	if a.settingsShowPage.Get() || !a.settingsOpen.Get() {
		t.Fatal("second back should return to the section list")
	}
}

func TestPredictiveBackLoadSupersedesPopupClose(t *testing.T) {
	a, app := newMobileFullScreenTestApp(t, mobileTestEnv(), 390, 844, nil)
	a.openSettings()
	app.Settle()
	gesture := app.StartBack(core.BackEdgeLeft, 0.4)
	if app.BackPreview().Moving == 0 {
		t.Fatal("expected a dialog preview")
	}
	a.getAccountDataSourceFn = func(ctx context.Context) (*matrix.AccountDataSource, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a.openAccountDataSource()
	app.Advance(0)
	gesture.Finish()
	app.Settle()
	if !a.settingsOpen.Get() || a.hasModal("account-data-source") || !app.Exists("role:dialog") {
		t.Fatal("finishing the gesture should cancel the new load and keep settings mounted")
	}
}

func TestSettingsNavMobileDeepLinkBack(t *testing.T) {
	a, _, app := newMobileBackTestApp(t, mobileTestEnv(), nil)
	a.openSettingsTab("translation-service")
	app.Settle()
	app.Find("id:translation-default-provider")
	before := app.BackUnhandled
	for _, page := range []string{"id:translation-enable-row", "id:settings-translation-row"} {
		app.Back()
		app.Settle()
		if !a.settingsOpen.Get() || !a.settingsShowPage.Get() {
			t.Fatalf("Back left the section before reaching %s", page)
		}
		app.Find(page)
	}
	app.Back()
	app.Settle()
	if !a.settingsOpen.Get() || a.settingsShowPage.Get() || app.Exists("id:settings-translation-row") {
		t.Fatal("Back from General did not return to the section list")
	}
	app.Back()
	app.Settle()
	if a.settingsOpen.Get() || app.BackUnhandled != before {
		t.Fatal("Back from the section list did not close settings cleanly")
	}
}
