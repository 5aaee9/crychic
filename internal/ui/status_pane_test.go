// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func TestStatusPanelProxyRowAndProblem(t *testing.T) {
	origStarted := appStarted
	appStarted = time.Now().Add(-time.Minute)
	t.Cleanup(func() { appStarted = origStarted })

	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	router.Apply(config.ProxyPrefs{
		Mode:   config.ProxyModeManual,
		Scheme: config.ProxySchemeSOCKS5,
		Host:   "127.0.0.1",
		Port:   1080,
		Bypass: []string{"internal.example.org"},
	}, "")

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HomeserverURL = "https://matrix.example.org"
		s.Account.SyncStatus = "erroring"
		s.Account.SyncError = "Get \"https://matrix.example.org/_matrix/client/v3/sync\": socks connect tcp 127.0.0.1:1080->matrix.example.org:443: connection refused"
	})

	installTestProxyRouter(t, router)
	svc := matrix.NewLocalService(st)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.matrix = svc

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	ui.Settle()

	ui.Press("id:conn-status")
	ui.Settle()
	ui.Find("text:Proxy connection failed")
	ui.Find("id:conn-proxy-row")
	ui.Find("text:SOCKS5 · 127.0.0.1:1080")

	// Bypassed homeserver updates the proxy row summary to Bypassed (direct).
	st.WithLock(func(s *state.Store) {
		s.Account.HomeserverURL = "https://internal.example.org"
		s.Account.SyncStatus = "ok"
		s.Account.SyncError = ""
	})
	a.NotifyStateChanged()
	settleNetworkUI(t, ui, "text:Bypassed (direct)")

	// Clicking the proxy row closes the status panel and opens Settings -> Network.
	ui.Press("id:conn-proxy-row")
	ui.Settle()
	if got := a.settingsTab.GetUntracked(); got != "storage" || !a.settingsOpen.GetUntracked() {
		t.Fatalf("settings = (open=%v, tab=%q), want (true, storage)", a.settingsOpen.GetUntracked(), got)
	}
	ui.Find("id:network-proxy-mode")
}

func TestStatusPanelDirectConnectionRow(t *testing.T) {
	origStarted := appStarted
	appStarted = time.Now().Add(-time.Minute)
	t.Cleanup(func() { appStarted = origStarted })

	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	router.Apply(config.ProxyPrefs{Mode: config.ProxyModeOff}, "")

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HomeserverURL = "https://matrix.example.org"
		s.Account.SyncStatus = "ok"
	})

	installTestProxyRouter(t, router)
	svc := matrix.NewLocalService(st)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.matrix = svc

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	ui.Settle()

	ui.Press("id:conn-status")
	ui.Settle()
	ui.Find("id:conn-proxy-row")
	ui.Find("text:Direct connection")
	if ui.Exists("text:Proxy") {
		t.Fatal("expected Proxy label to be hidden when using direct connection")
	}
}

func TestStatusPanelLocalSyncError(t *testing.T) {
	origStarted := appStarted
	appStarted = time.Now().Add(-time.Minute)
	t.Cleanup(func() { appStarted = origStarted })

	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HomeserverURL = "https://matrix.example.org"
		s.Account.SyncStatus = "erroring"
		s.Account.SyncError = `failed to process joined room !r:example.org: failed to save event $e: sql: converting argument $11 type: jsontext: invalid UTF-8 within "/preview_text"`
	})

	svc := matrix.NewLocalService(st)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.matrix = svc

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	ui.Settle()

	ui.Press("id:conn-status")
	ui.Settle()
	ui.Find("text:Sync problem")
	ui.Find("text:Could not save synced data")
	if ui.Exists("text:Server problem") {
		t.Fatal("local sync error reported as Server problem")
	}
}
