// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/netproxy"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

func settleNetworkUI(t *testing.T, ui *nsgotest.App, selector string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ui.Settle()
		if ui.Exists(selector) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("network UI did not reach %s; texts=%v", selector, ui.Texts())
}

func TestNetworkSettingsTabAndManualProxyFlow(t *testing.T) {
	var mu sync.Mutex
	detected := netproxy.SystemProxy{HTTPS: "http://127.0.0.1:7890"}
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy {
			mu.Lock()
			defer mu.Unlock()
			return detected
		}),
	)

	secrets := &secretstoretest.Memory{}
	cfgDir := t.TempDir()
	prefs := config.DefaultPreferences()
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Account.HomeserverURL = "https://hs.example.org"
	})

	a := NewApp(config.Dirs{Config: cfgDir}, configtest.PrefsStore(t, cfgDir, prefs), st)
	installTestProxyRouter(t, router)
	a.SetProxySecrets(secrets)

	var testedPrefs config.ProxyPrefs
	var testedPassword, testedTarget string
	a.testProxyConnFn = func(_ context.Context, p config.ProxyPrefs, pw, target string) netproxy.TestResult {
		mu.Lock()
		testedPrefs = p.Clone()
		testedPassword = pw
		testedTarget = target
		mu.Unlock()
		return netproxy.TestResult{OK: true, StatusCode: 200, Latency: 48 * time.Millisecond}
	}

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("storage")
	settleNetworkUI(t, ui, "text:HTTP · 127.0.0.1:7890 (System)")

	// Refreshing system proxy updates the detected summary live.
	mu.Lock()
	detected = netproxy.SystemProxy{PAC: true, PACURL: "https://proxy.example/wpad.dat"}
	mu.Unlock()
	// The form refreshes once as it opens, showing a spinner in place of the
	// button until that is done.
	settleNetworkUI(t, ui, "id:network-proxy-refresh")
	ui.Press("id:network-proxy-refresh")
	settleNetworkUI(t, ui, "text:Automatic proxy script (PAC) is not supported; connecting directly.")

	// Switch to Manual mode; default bypass entries are prefilled.
	ui.Press("id:network-proxy-mode")
	ui.Settle()
	ui.Press("text:Manual")
	ui.Settle()
	ui.Find("id:network-proxy-scheme")
	ui.Find("id:network-proxy-host")
	ui.Find("id:network-proxy-port")

	// Choose SOCKS5 and fill credentials.
	ui.Press("id:network-proxy-scheme")
	ui.Settle()
	ui.Press("text:SOCKS5")
	ui.Settle()
	ui.Type("id:network-proxy-host >> role:textbox", "127.0.0.1")
	ui.Type("id:network-proxy-port >> role:textbox", "1080")
	ui.Type("id:network-proxy-username >> role:textbox", "alice")
	ui.Type("id:network-proxy-password >> role:textbox", "synthetic-proxy-secret")
	ui.Settle()

	// Test draft before applying.
	ui.Press("id:network-proxy-test")
	settleNetworkUI(t, ui, "text:Connected · 48 ms")
	mu.Lock()
	gotPrefs, gotPW, gotTarget := testedPrefs, testedPassword, testedTarget
	mu.Unlock()
	if gotPrefs.Mode != config.ProxyModeManual || gotPrefs.Scheme != config.ProxySchemeSOCKS5 || gotPrefs.Host != "127.0.0.1" || gotPrefs.Port != 1080 || gotPrefs.Username != "alice" {
		t.Fatalf("tested prefs = %+v", gotPrefs)
	}
	if gotPW != "synthetic-proxy-secret" {
		t.Fatalf("tested password = %q, want synthetic-proxy-secret", gotPW)
	}
	if gotTarget != "https://hs.example.org/_matrix/client/versions" {
		t.Fatalf("tested target = %q, want homeserver versions URL", gotTarget)
	}
	if !slices.Equal(gotPrefs.Bypass, config.DefaultProxyBypass()) {
		t.Fatalf("default bypass = %v, want %v", gotPrefs.Bypass, config.DefaultProxyBypass())
	}

	// Apply saves preferences, writes password to secretstore, and hot-updates router.
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Proxy settings applied")
	a.prefsStore.Flush()
	loaded := configtest.LoadPreferences(t, cfgDir).Proxy
	if loaded.Mode != config.ProxyModeManual || loaded.Scheme != config.ProxySchemeSOCKS5 || loaded.Host != "127.0.0.1" || loaded.Port != 1080 || loaded.CredentialID != config.ProxyCredentialID {
		t.Fatalf("persisted proxy = %+v", loaded)
	}
	if val, found, err := secrets.Get(config.ProxyCredentialID); err != nil || !found || val != "synthetic-proxy-secret" {
		t.Fatalf("secretstore = (%q, %v, %v), want saved password", val, found, err)
	}
	if route := router.EffectiveRoute("https://matrix.org"); route.Direct || route.Scheme != "socks5" || route.Host != "127.0.0.1:1080" {
		t.Fatalf("effective route = %+v", route)
	}

	// Clearing saved password removes credential reference and secret.
	ui.Press("id:network-proxy-clear-password")
	ui.Settle()
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Proxy settings applied")
	if got := a.prefsStore.Get().Proxy.CredentialID; got != "" {
		t.Fatalf("credential_id after clear = %q, want empty", got)
	}
	if _, found, _ := secrets.Get(config.ProxyCredentialID); found {
		t.Fatal("secret was not deleted after clearing saved password")
	}

	// Switching to Off routes directly while preserving saved manual host/port.
	ui.Press("id:network-proxy-mode")
	ui.Settle()
	ui.Press("text:Off")
	ui.Settle()
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Proxy settings applied")
	gotOff := a.prefsStore.Get().Proxy
	if gotOff.Mode != config.ProxyModeOff || gotOff.Host != "127.0.0.1" || gotOff.Port != 1080 {
		t.Fatalf("proxy after off = %+v", gotOff)
	}
	if route := router.EffectiveRoute("https://matrix.org"); !route.Direct {
		t.Fatalf("expected direct route in off mode, got %+v", route)
	}

	// Switching UI locale updates network settings live.
	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	ui.Find("text:网络 >> nth=0")
	ui.Find("text:代理模式")
	ui.Find("text:测试连接")
}

// Where the system's proxy cannot be read, following it connects directly,
// so the form offers and shows only manual and off.
func TestNetworkSettingsWithoutSystemProxy(t *testing.T) {
	prev := systemProxyDetectable
	systemProxyDetectable = false
	t.Cleanup(func() { systemProxyDetectable = prev })
	installTestProxyRouter(t, netproxy.NewRouter(netproxy.WithGetenv(func(string) string { return "" })))

	cfgDir := t.TempDir()
	a := NewApp(config.Dirs{Config: cfgDir}, configtest.PrefsStore(t, cfgDir, config.DefaultPreferences()), loggedInStoreForI18nTest())
	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("storage")
	settleNetworkUI(t, ui, `id:network-proxy-mode >> text:"Off"`)
	if ui.Exists("id:network-proxy-system-row") {
		t.Fatal("system proxy row shown where it cannot be read")
	}
	ui.Press("id:network-proxy-mode")
	ui.Settle()
	if ui.Exists(`text:"Follow system"`) {
		t.Fatal("follow system offered where the system proxy cannot be read")
	}
	ui.Find(`role:menu >> text:"Manual"`)
}

func TestNetworkSettingsValidationAndTestError(t *testing.T) {
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	installTestProxyRouter(t, router)
	a.testProxyConnFn = func(context.Context, config.ProxyPrefs, string, string) netproxy.TestResult {
		return netproxy.TestResult{OK: false, StatusCode: 407, ErrKind: netproxy.TestErrProxyAuth}
	}

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 760), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("network")
	ui.Settle()

	ui.Press("id:network-proxy-mode")
	ui.Settle()
	ui.Press("text:Manual")
	ui.Settle()

	// Missing host/port fails validation without overwriting preferences.
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Check the proxy host, port, and bypass entries")
	if a.prefsStore.Get().Proxy.Mode != config.ProxyModeSystem {
		t.Fatalf("invalid apply overwrote saved mode: %+v", a.prefsStore.Get().Proxy)
	}

	// Valid draft hitting 407 shows proxy authentication failure.
	ui.Type("id:network-proxy-host >> role:textbox", "127.0.0.1")
	ui.Type("id:network-proxy-port >> role:textbox", "8080")
	ui.Settle()
	ui.Press("id:network-proxy-test")
	settleNetworkUI(t, ui, "text:Proxy authentication failed")
}

type blockedProxyStore struct {
	secretstoretest.Memory
	release chan struct{}
}

func (s *blockedProxyStore) Set(account, value string) error {
	<-s.release
	return s.Memory.Set(account, value)
}

func TestProxySaveSurvivesFormReopen(t *testing.T) {
	secrets := &blockedProxyStore{release: make(chan struct{})}
	unblock := sync.OnceFunc(func() { close(secrets.release) })
	defer unblock()
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	installTestProxyRouter(t, router)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.Initialized = true })
	prefs := config.DefaultPreferences()
	prefs.Proxy = config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: "127.0.0.1", Port: 7890}
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetProxySecrets(secrets)
	ui := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.openLoginProxy("")
	ui.Settle()
	ui.Type("id:network-proxy-password >> role:textbox", "synthetic-proxy-secret")
	ui.Settle()
	ui.Press("id:network-proxy-apply")
	a.loginProxyOpen.Set(false)
	ui.Settle()
	a.openLoginProxy("")
	ui.Settle()
	ui.Type("id:network-proxy-username >> role:textbox", "alice")
	ui.Settle()
	if !ui.Find("id:network-proxy-apply").Props.Disabled || !ui.Find("id:network-proxy-test").Props.Disabled {
		t.Fatal("reopened form allowed another request during the credential write")
	}
	unblock()
	settleNetworkUI(t, ui, "id:network-proxy-clear-password")
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Proxy settings applied")
	if got := a.prefsStore.Get().Proxy; got.Username != "alice" || got.CredentialID != config.ProxyCredentialID {
		t.Fatalf("reopened form lost the new draft or the saved credential: %+v", got)
	}
}

func TestLoginProxyDialogAndTarget(t *testing.T) {
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }),
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) { s.Account.Initialized = true })
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	installTestProxyRouter(t, router)

	var seenTarget string
	a.testProxyConnFn = func(_ context.Context, _ config.ProxyPrefs, _, target string) netproxy.TestResult {
		seenTarget = target
		return netproxy.TestResult{OK: true, StatusCode: 200, Latency: 25 * time.Millisecond}
	}

	ui := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	ui.Settle()

	// Enter custom homeserver on login page, open proxy dialog, and test connection.
	ui.Type("role:textbox >> nth=0", "chat.example.org")
	ui.Settle()
	ui.Press("id:login-proxy-button")
	ui.Settle()
	ui.Find("id:network-proxy-mode")

	ui.Press("id:network-proxy-test")
	settleNetworkUI(t, ui, "text:Connected · 25 ms")
	if seenTarget != "https://chat.example.org/_matrix/client/versions" {
		t.Fatalf("login proxy test target = %q, want https://chat.example.org/_matrix/client/versions", seenTarget)
	}

	// Apply manual proxy directly from login screen.
	ui.Press("id:network-proxy-mode")
	ui.Settle()
	ui.Press("text:Manual")
	ui.Settle()
	ui.Type("id:network-proxy-host >> role:textbox", "127.0.0.1")
	ui.Type("id:network-proxy-port >> role:textbox", "7890")
	ui.Settle()
	ui.Press("id:network-proxy-apply")
	settleNetworkUI(t, ui, "text:Proxy settings applied")
	if route := router.EffectiveRoute("https://chat.example.org"); route.Direct || route.Host != "127.0.0.1:7890" {
		t.Fatalf("router route after login apply = %+v", route)
	}
}

func installTestProxyRouter(t *testing.T, r *netproxy.Router) {
	t.Helper()
	prevRouter := netproxy.Default()
	transport := http.DefaultTransport.(*http.Transport)
	prevProxy := transport.Proxy
	netproxy.InstallDefault(r)
	t.Cleanup(func() {
		netproxy.InstallDefault(prevRouter)
		transport.Proxy = prevProxy
	})
}
