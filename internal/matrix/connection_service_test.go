// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/connstate"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func testProxyRouter() *netproxy.Router {
	return netproxy.NewRouter(netproxy.WithGetenv(func(string) string { return "" }), netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy { return netproxy.SystemProxy{} }))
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

func proxyPrefsFor(srv *httptest.Server) config.ProxyPrefs {
	addr := srv.Listener.Addr().(*net.TCPAddr)
	return config.ProxyPrefs{Mode: config.ProxyModeManual, Scheme: config.ProxySchemeHTTP, Host: addr.IP.String(), Port: addr.Port}
}

func TestApplyNetworkProxyHotSwitchesClient(t *testing.T) {
	router := testProxyRouter()
	installTestProxyRouter(t, router)
	s, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)
	server := func(name string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Route", name)
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	direct := server("direct")
	for _, route := range []string{"A", "B", "direct"} {
		target := "http://example.invalid/"
		prefs := config.ProxyPrefs{Mode: config.ProxyModeOff}
		if route == "direct" {
			target = direct.URL
		} else {
			prefs = proxyPrefsFor(server(route))
		}
		router.Apply(prefs, "")
		s.ApplyNetworkProxy()
		identityClient := s.identity.HTTPClient()
		clients := s.media.Clients()
		for _, client := range append(clients, s.client.Client.Client, identityClient) {
			if route == "direct" && (client == clients[len(clients)-1] || client == identityClient) {
				continue
			}
			resp, err := client.Get(target)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := resp.Header.Get("X-Route"); got != route {
				t.Fatalf("route %q, want %q", got, route)
			}
		}
	}
}

func TestAccountManagerNetworkAndResumeRefreshProxyOnce(t *testing.T) {
	var detectCalls atomic.Int32
	var mu sync.Mutex
	detected := netproxy.SystemProxy{HTTP: "http://127.0.0.1:7890", HTTPS: "http://127.0.0.1:7890"}
	router := netproxy.NewRouter(
		netproxy.WithGetenv(func(string) string { return "" }),
		netproxy.WithSystemDetector(func(context.Context) netproxy.SystemProxy {
			detectCalls.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return detected
		}),
	)
	installTestProxyRouter(t, router)

	base := t.TempDir()
	dirs := config.Dirs{Config: base, Data: base, Cache: base, Logs: base}
	mgr := NewAccountManager(dirs, configtest.PrefsStore(t, base, config.DefaultPreferences()), zerolog.Nop(), nil)
	t.Cleanup(mgr.FlushAndStop)

	detectCalls.Store(0)
	mu.Lock()
	detected = netproxy.SystemProxy{HTTP: "http://127.0.0.1:7891", HTTPS: "http://127.0.0.1:7891"}
	mu.Unlock()
	mgr.SetNetworkOnline(true)
	if got := detectCalls.Load(); got != 1 {
		t.Fatalf("SetNetworkOnline detect calls = %d, want 1", got)
	}
	if got := router.EffectiveRoute("https://example.org").Host; got != "127.0.0.1:7891" {
		t.Fatalf("route after SetNetworkOnline = %q, want 127.0.0.1:7891", got)
	}

	detectCalls.Store(0)
	mu.Lock()
	detected = netproxy.SystemProxy{HTTP: "http://127.0.0.1:7892", HTTPS: "http://127.0.0.1:7892"}
	mu.Unlock()
	mgr.Resumed()
	if got := detectCalls.Load(); got != 1 {
		t.Fatalf("Resumed detect calls = %d, want 1", got)
	}
	if got := router.EffectiveRoute("https://example.org").Host; got != "127.0.0.1:7892" {
		t.Fatalf("route after Resumed = %q, want 127.0.0.1:7892", got)
	}
}

func TestSyncStatusUsesFailureInsteadOfDisplayText(t *testing.T) {
	store := state.NewStore()
	store.WithLock(func(st *state.Store) { st.Account.Initialized, st.Account.LoggedIn = true, true })
	s := NewLocalService(store)
	s.handleEvent(&jsoncmd.SyncStatus{Type: jsoncmd.SyncStatusErroring, Error: "HTTP 502", Failure: connstate.Failure{State: connstate.LocalError, Problem: connstate.ProblemLocal}})
	if got, problem := s.Conn().ConnState(); got != connstate.LocalError || problem != connstate.ProblemLocal {
		t.Fatalf("sync failure: %v, %v", got, problem)
	}
	s.handleEvent(&jsoncmd.SyncStatus{Type: jsoncmd.SyncStatusOK})
	if got, problem := s.Conn().ConnState(); got != connstate.Online || problem != connstate.ProblemNone {
		t.Fatalf("sync recovery: %v, %v", got, problem)
	}
}
