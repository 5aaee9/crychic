// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/netproxy"
	"crychic/internal/state"
)

func TestClassifySyncError(t *testing.T) {
	cases := []struct {
		text    string
		state   ConnState
		problem ConnProblem
	}{
		{`Get "https://example.org/_matrix/client/v3/sync": dial tcp: lookup example.org: no such host`, ConnOffline, ProblemNoNetwork},
		{`Get "https://example.org/_matrix/client/v3/sync": dial tcp 192.0.2.1:443: connect: connection refused`, ConnOffline, ProblemNoNetwork},
		{`Get "https://example.org/_matrix/client/v3/sync": net/http: timeout awaiting response headers`, ConnOffline, ProblemTimeout},
		{`Get "https://example.org/_matrix/client/v3/sync": tls: failed to verify certificate: x509: certificate signed by unknown authority`, ConnServerError, ProblemCertificate},
		{"HTTP 407", ConnOffline, ProblemProxy},
		{"proxyconnect tcp: i/o timeout", ConnOffline, ProblemProxy},
		{"socks connect tcp: connection refused", ConnOffline, ProblemProxy},
		{"SOCKS5: username/password authentication failed", ConnOffline, ProblemProxy},
		{`M_LIMIT_EXCEEDED (HTTP 429): Too Many Requests`, ConnServerError, ProblemRateLimited},
		{`failed to GET /_matrix/client/v3/sync (HTTP 502): Bad Gateway`, ConnServerError, ProblemServerDown},
		{`M_UNKNOWN_TOKEN (HTTP 401): Invalid access token`, ConnAccountError, ProblemSessionEnded},
		{`failed to refresh access token: failed to POST /oauth2/token (HTTP 502)`, ConnServerError, ProblemServerDown},
		{`failed to refresh access token: invalid_grant (HTTP 400): token revoked`, ConnAccountError, ProblemSessionEnded},
		{`M_USER_LOCKED (HTTP 401): This account has been locked`, ConnAccountError, ProblemAccountLocked},
		{`M_USER_SUSPENDED (HTTP 403): This account has been suspended`, ConnAccountError, ProblemAccountSuspended},
		{`something nobody has seen before`, ConnServerError, ProblemUnknown},
	}
	for _, c := range cases {
		state, problem := classifySyncError(c.text)
		if state != c.state || problem != c.problem {
			t.Errorf("classifySyncError(%q) = %v, %v; want %v, %v", c.text, state, problem, c.state, c.problem)
		}
	}
}

func TestNetMeterCountsTraffic(t *testing.T) {
	body := strings.Repeat("x", 10_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()

	m := newNetMeter()
	c := &http.Client{}
	m.meterClient(c)
	resp, err := c.Post(srv.URL, "text/plain", strings.NewReader(strings.Repeat("y", 5_000)))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if rx := m.rx.Load(); rx < 10_000 {
		t.Errorf("rx = %d, want at least the body", rx)
	}
	if tx := m.tx.Load(); tx < 5_000 {
		t.Errorf("tx = %d, want at least the body", tx)
	}
	// A clone of a metered transport stays metered, as hicli's reset makes.
	clone := c.Transport.(*http.Transport).Clone()
	before := m.rx.Load()
	resp, err = (&http.Client{Transport: clone}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if m.rx.Load()-before < 10_000 {
		t.Error("cloned transport is not metered")
	}
}

func TestNetMeterSampleAndLatency(t *testing.T) {
	m := newNetMeter()
	start := m.lastSample
	m.rx.Add(2000)
	m.sample(start.Add(2 * time.Second))
	if got := m.rxRate[0]; got != 1000 {
		t.Errorf("rx rate = %v, want 1000", got)
	}
	if len(m.latency) != 0 {
		t.Error("latency sampled before any measurement")
	}
	m.observeLatency(100 * time.Millisecond)
	m.observeLatency(200 * time.Millisecond)
	if m.smoothed <= 100 || m.smoothed >= 200 {
		t.Errorf("smoothed latency = %v, want between the samples", m.smoothed)
	}
	for i := range netHistoryLen + 5 {
		m.sample(start.Add(time.Duration(3+i) * time.Second))
	}
	if len(m.rxRate) != netHistoryLen || len(m.latency) != netHistoryLen {
		t.Errorf("history = %d, %d; want %d", len(m.rxRate), len(m.latency), netHistoryLen)
	}
}

func TestNetMeterWaitRetry(t *testing.T) {
	m := newNetMeter()
	m.wake <- struct{}{} // a stale wake from before the failure
	done := make(chan struct{})
	go func() {
		m.waitRetry(time.Minute, nil)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("a stale wake ended the wait")
	case <-time.After(50 * time.Millisecond):
	}
	m.wake <- struct{}{}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("retry did not end the wait")
	}

	start := time.Now()
	var stopped atomic.Bool
	go func() {
		time.Sleep(50 * time.Millisecond)
		stopped.Store(true)
	}()
	m.waitRetry(time.Minute, func() bool { return !stopped.Load() })
	if time.Since(start) > time.Second {
		t.Error("stopping sync did not end the wait")
	}
}

func TestNetMeterDialCounts(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			_, _ = c.Write([]byte("hello"))
			_ = c.Close()
		}
	}()
	m := newNetMeter()
	conn, err := m.wrapDial(nil)(context.Background(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("abc"))
	_, _ = io.ReadAll(conn)
	_ = conn.Close()
	if m.tx.Load() != 3 || m.rx.Load() != 5 {
		t.Errorf("tx, rx = %d, %d; want 3, 5", m.tx.Load(), m.rx.Load())
	}
}

func TestNetMeterSyncDeadline(t *testing.T) {
	m := newNetMeter()
	notified := make(chan struct{}, 1)
	notify := func() { notified <- struct{}{} }

	initial := httptest.NewRequest(http.MethodGet, "https://example.org/_matrix/client/v3/sync?timeout=0", nil)
	m.syncStarted(initial, notify)
	if m.syncDue.Load() != 0 {
		t.Fatal("a sync without a timeout got a deadline")
	}

	poll := httptest.NewRequest(http.MethodGet, "https://example.org/_matrix/client/v3/sync?timeout=30000", nil)
	m.syncStarted(poll, notify)
	if m.syncOverdue() {
		t.Fatal("a fresh long poll is overdue")
	}
	m.syncDue.Store(time.Now().Add(-time.Second).UnixNano())
	if !m.syncOverdue() {
		t.Fatal("a long poll past its deadline is not overdue")
	}
	m.syncDue.Store(0)
	if m.syncOverdue() {
		t.Fatal("an answered long poll is overdue")
	}
	select {
	case <-notified:
		t.Fatal("notified before the deadline")
	default:
	}
}

func TestProbeInternet(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, connectivityBody)
	}))
	defer ok.Close()
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://login.example/", http.StatusFound)
	}))
	defer portal.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	m := newNetMeter()
	ctx := context.Background()
	for _, c := range []struct {
		url  string
		want internetState
	}{{ok.URL, internetUp}, {portal.URL, internetPortal}, {down.URL, internetDown}} {
		if got := probeInternet(ctx, m.probeClient, c.url); got != c.want {
			t.Errorf("probeInternet(%s) = %v, want %v", c.url, got, c.want)
		}
	}

	m.internet.Store(uint32(internetUp))
	if s, p := m.locate(ConnOffline, ProblemProxy); s != ConnOffline || p != ProblemProxy {
		t.Errorf("proxy failure: %v, %v", s, p)
	}
	if s, p := m.locate(ConnOffline, ProblemTimeout); s != ConnServerError || p != ProblemTimeout {
		t.Errorf("internet up: %v, %v", s, p)
	}
	m.internet.Store(uint32(internetDown))
	if s, p := m.locate(ConnOffline, ProblemTimeout); s != ConnOffline || p != ProblemTimeout {
		t.Errorf("internet down: %v, %v", s, p)
	}
}

func TestRetryDelay(t *testing.T) {
	for n, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 5: 16 * time.Second, 6: retryMax, 50: retryMax} {
		for range 20 {
			if got := retryDelay(n); got < want*8/10 || got > want*12/10 {
				t.Fatalf("retryDelay(%d) = %v, want %v ± 20%%", n, got, want)
			}
		}
	}
}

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
		s.net.internet.Store(uint32(internetUp))
		router.Apply(prefs, "")
		s.ApplyNetworkProxy()
		if internetState(s.net.internet.Load()) != internetUnknown {
			t.Fatal("stale connectivity result")
		}
		identityClient := s.identityHTTPClient()
		for _, client := range append(s.media.clients(), s.client.Client.Client, s.net.probeClient, identityClient) {
			if route == "direct" && (client == s.media.publicClient || client == identityClient) {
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

func TestNetworkChangeAndResume(t *testing.T) {
	store := state.NewStore()
	store.WithLock(func(st *state.Store) {
		st.Account.Initialized, st.Account.LoggedIn, st.Account.SyncStatus = true, true, "ok"
	})
	s, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), store, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Stop)

	s.net.failures.Store(4)
	s.SetNetworkOnline(false)
	if state, _ := s.ConnState(); state != ConnOffline {
		t.Fatalf("no route: %v, want offline", state)
	}
	s.SetNetworkOnline(true)
	if state, _ := s.ConnState(); state != ConnOnline {
		t.Fatalf("route back: %v, want online", state)
	}
	if s.net.failures.Load() != 0 {
		t.Error("a network change did not start the backoff over")
	}

	s.net.failures.Store(4)
	s.net.lastAnswer.Store(time.Now().UnixNano())
	s.Resumed()
	if s.net.failures.Load() != 4 {
		t.Error("a fresh connection was retried on resume")
	}
	s.net.lastAnswer.Store(time.Now().Add(-2 * resumeStaleAfter).UnixNano())
	s.Resumed()
	if s.net.failures.Load() != 0 {
		t.Error("a stale connection was not retried on resume")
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
	mgr := NewAccountManager(dirs, config.NewPrefsStore(base, config.DefaultPreferences()), zerolog.Nop(), nil)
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
