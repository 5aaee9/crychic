// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package netfault

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// matrixServer answers like a homeserver and counts the requests it got.
func matrixServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"next_batch":"s1"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func faultClient(store *Store) *http.Client {
	c := &http.Client{Transport: &http.Transport{}}
	store.WrapClient(c)
	return c
}

func TestServerPresets(t *testing.T) {
	for _, tc := range []struct {
		server Server
		status int
		body   string
	}{
		{ServerRateLimited, http.StatusTooManyRequests, "M_LIMIT_EXCEEDED"},
		{ServerFailing, http.StatusServiceUnavailable, "M_UNKNOWN"},
		{ServerGarbled, http.StatusOK, `{"next_batch":"simulated"`},
	} {
		store := NewStore()
		srv, hits := matrixServer(t)
		store.Set(Config{Server: tc.server})
		resp, err := faultClient(store).Get(srv.URL + "/_matrix/client/v3/sync")
		if err != nil {
			t.Fatalf("server %v: %v", tc.server, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tc.status || !strings.Contains(string(body), tc.body) {
			t.Fatalf("server %v: got %d %s, want %d with %s", tc.server, resp.StatusCode, body, tc.status, tc.body)
		}
		if hits.Load() != 0 {
			t.Fatalf("server %v: %d requests reached the server", tc.server, hits.Load())
		}
		if tc.server == ServerRateLimited && resp.Header.Get("Retry-After") == "" {
			t.Fatal("rate limited response has no Retry-After header")
		}
	}
}

func TestServerOffPassesThrough(t *testing.T) {
	store := NewStore()
	srv, hits := matrixServer(t)
	resp, err := faultClient(store).Get(srv.URL + "/_matrix/client/v3/sync")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || hits.Load() != 1 {
		t.Fatalf("got %d with %d hits", resp.StatusCode, hits.Load())
	}
}

func TestSilentServerHoldsUntilCancelled(t *testing.T) {
	store := NewStore()
	srv, hits := matrixServer(t)
	store.Set(Config{Server: ServerSilent})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/_matrix/client/v3/sync", nil)
	if _, err := faultClient(store).Do(req); err == nil {
		t.Fatal("silent server answered")
	}
	if hits.Load() != 0 {
		t.Fatal("silent request reached the server")
	}
}

func TestSilentServerWakesWhenSimulationEnds(t *testing.T) {
	store := NewStore()
	srv, hits := matrixServer(t)
	store.Set(Config{Server: ServerSilent})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/_matrix/client/v3/sync", nil)
		resp, err := faultClient(store).Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	time.Sleep(50 * time.Millisecond)
	store.Set(Config{})
	select {
	case code := <-done:
		if code != http.StatusOK || hits.Load() != 1 {
			t.Fatalf("got %d with %d hits after ending the simulation", code, hits.Load())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("request stayed held after the simulation ended")
	}
}

func TestConnectionPresetDelaysRequests(t *testing.T) {
	store := NewStore()
	srv, _ := matrixServer(t)
	store.Set(Config{Connection: ConnectionSlow})
	client := faultClient(store)
	// Wrapping an already wrapped client must not charge the round trip twice.
	store.WrapClient(client)

	start := time.Now()
	resp, err := client.Get(srv.URL + "/_matrix/client/v3/versions")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	elapsed := time.Since(start)
	prof := linkFor(ConnectionSlow)
	if elapsed < prof.rtt || elapsed > prof.rtt+prof.jitter+150*time.Millisecond {
		t.Fatalf("request took %v, want between %v and %v", elapsed, prof.rtt, prof.rtt+prof.jitter+150*time.Millisecond)
	}
}

func TestWrapClientKeepsTransportReachable(t *testing.T) {
	store := NewStore()
	base := &http.Transport{}
	c := &http.Client{Transport: base}
	if got := BaseTransport(c); got != base {
		t.Fatalf("BaseTransport before wrap = %p, want %p", got, base)
	}
	store.WrapClient(c)
	if _, ok := c.Transport.(*faultTransport); !ok {
		t.Fatalf("wrapped transport is %T", c.Transport)
	}
	if got := BaseTransport(c); got != base {
		t.Fatalf("BaseTransport after wrap = %p, want %p", got, base)
	}
	store.WrapClient(c)
	ft, ok := c.Transport.(*faultTransport)
	if !ok || ft.base != base {
		t.Fatalf("second wrap changed the transport: %T %v", c.Transport, ft)
	}
}
