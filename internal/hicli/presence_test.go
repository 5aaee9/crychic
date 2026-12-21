// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
)

func TestPresenceStatusRequestAlwaysSendsStatusMsg(t *testing.T) {
	for _, tc := range []struct {
		req  presenceStatusRequest
		want string
	}{
		{presenceStatusRequest{Presence: event.PresenceUnavailable}, `{"presence":"unavailable","status_msg":""}`},
		{presenceStatusRequest{Presence: event.PresenceOnline, StatusMsg: "lunch"}, `{"presence":"online","status_msg":"lunch"}`},
	} {
		got, err := json.Marshal(tc.req)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("got %s, want %s", got, tc.want)
		}
	}
}

func TestSlidingPresenceKeepalive(t *testing.T) {
	const self = id.UserID("@me:example.org")
	var (
		puts  atomic.Int32
		unrec atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if unrec.Load() {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized"}`))
			return
		}
		if r.URL.Path == "/_matrix/client/v3/presence/"+string(self)+"/status" {
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"presence":"online","status_msg":"lunch"}`))
				return
			}
			puts.Add(1)
			_, _ = w.Write([]byte(`{}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	cli, err := mautrix.NewClient(srv.URL, self, "tok")
	if err != nil {
		t.Fatal(err)
	}
	cli.DefaultHTTPRetries = 0
	var desired atomic.Value
	desired.Store(event.PresenceOnline)
	var seenPresence atomic.Int32
	hc := &HiClient{
		Client:                  cli,
		Account:                 &database.Account{UserID: self, DeviceID: "DEV", HomeserverURL: srv.URL},
		SlidingPresenceInterval: 15 * time.Millisecond,
		SyncHooks: SyncHooks{
			DesiredPresence: func() event.Presence { return desired.Load().(event.Presence) },
			Presence:        func(evts []*event.Event) { seenPresence.Add(int32(len(evts))) },
		},
	}

	// Failing sync skips keepalive.
	hc.slidingFailing.Store(true)
	if _, err := hc.keepalivePresenceOnce(t.Context()); err != nil {
		t.Fatalf("keepalive while failing returned error: %v", err)
	}
	if puts.Load() != 0 {
		t.Fatalf("keepalive ran while failing: puts=%d", puts.Load())
	}
	hc.slidingFailing.Store(false)

	// Offline desired presence skips keepalive.
	desired.Store(event.PresenceOffline)
	if _, err := hc.keepalivePresenceOnce(t.Context()); err != nil {
		t.Fatalf("keepalive while offline returned error: %v", err)
	}
	if puts.Load() != 0 {
		t.Fatalf("keepalive ran while offline: puts=%d", puts.Load())
	}
	desired.Store(event.PresenceOnline)

	// Loop ticks and emits presence updates until stopped.
	stop := hc.startSlidingPresenceKeepalive(t.Context())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && puts.Load() < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	if puts.Load() < 2 || seenPresence.Load() < 2 {
		stop()
		t.Fatalf("keepalive did not tick: puts=%d seen=%d", puts.Load(), seenPresence.Load())
	}

	// M_UNRECOGNIZED marks presence unsupported and stops further keepalives.
	unrec.Store(true)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !hc.PresenceUnsupported() {
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	if !hc.PresenceUnsupported() {
		t.Fatal("M_UNRECOGNIZED did not mark presence unsupported")
	}
}

func TestPresenceRateLimitDelay(t *testing.T) {
	httpErrWithBody := mautrix.HTTPError{
		Response: &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}},
		RespError: &mautrix.RespError{
			ErrCode:    mautrix.MLimitExceeded.ErrCode,
			StatusCode: http.StatusTooManyRequests,
			ExtraData:  map[string]any{"retry_after_ms": float64(2500)},
		},
	}
	if got, ok := PresenceRateLimitDelay(httpErrWithBody); !ok || got != 2500*time.Millisecond {
		t.Fatalf("retry_after_ms = %v, %v; want 2.5s, true", got, ok)
	}

	httpErrWithHeader := mautrix.HTTPError{
		Response: &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": {"7"}},
		},
	}
	if got, ok := PresenceRateLimitDelay(httpErrWithHeader); !ok || got != 7*time.Second {
		t.Fatalf("Retry-After header = %v, %v; want 7s, true", got, ok)
	}

	httpErrClamped := mautrix.HTTPError{
		Response: &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}},
		RespError: &mautrix.RespError{
			ErrCode:   mautrix.MLimitExceeded.ErrCode,
			ExtraData: map[string]any{"retry_after_ms": float64(600_000)},
		},
	}
	if got, ok := PresenceRateLimitDelay(httpErrClamped); !ok || got != presenceRateLimitMaxDelay {
		t.Fatalf("clamped = %v, %v; want %v, true", got, ok, presenceRateLimitMaxDelay)
	}

	httpErrFallback := mautrix.HTTPError{
		Response: &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}},
	}
	if got, ok := PresenceRateLimitDelay(httpErrFallback); !ok || got != presenceRateLimitFallback {
		t.Fatalf("fallback = %v, %v; want %v, true", got, ok, presenceRateLimitFallback)
	}

	if _, ok := PresenceRateLimitDelay(errors.New("other")); ok {
		t.Fatal("non-429 error reported as rate limited")
	}
}

func TestSlidingPresenceKeepaliveDeferAndRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const self = id.UserID("@me:example.org")
		var (
			puts      atomic.Int32
			limitNext atomic.Bool
		)
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"presence":"online","status_msg":""}`))
				return
			}
			puts.Add(1)
			if limitNext.Swap(false) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":40}`))
				return
			}
			_, _ = w.Write([]byte(`{}`))
		}))

		cli, err := mautrix.NewClient("http://matrix.example.org", self, "tok")
		if err != nil {
			t.Fatal(err)
		}
		cli.Client = srv.Client()
		cli.DefaultHTTPRetries = 0
		hc := &HiClient{
			Client:                  cli,
			Account:                 &database.Account{UserID: self, DeviceID: "DEV", HomeserverURL: "http://matrix.example.org"},
			SlidingPresenceInterval: 120 * time.Millisecond,
			SyncHooks: SyncHooks{
				DesiredPresence: func() event.Presence { return event.PresenceOnline },
			},
		}

		// A recent manual publish defers the initial keepalive PUT instead of doubling up.
		if _, _, err := hc.PublishPresence(t.Context(), event.PresenceOnline, nil); err != nil {
			t.Fatalf("initial PublishPresence: %v", err)
		}
		limitNext.Store(true)
		stop := hc.startSlidingPresenceKeepalive(t.Context())
		defer stop()

		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if got := puts.Load(); got != 1 {
			t.Fatalf("keepalive did not defer after recent publish: puts=%d, want 1", got)
		}

		// After the interval elapses, keepalive hits 429 (puts=2), waits retry_after_ms,
		// and recovers on the next attempt (puts=3) clearing the cooldown.
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if got := puts.Load(); got != 3 {
			t.Fatalf("keepalive did not recover after 429: puts=%d, want 3", got)
		}
		if rem := hc.PresenceRetryAfter(); rem != 0 {
			t.Fatalf("PresenceRetryAfter after recovery = %v, want 0", rem)
		}
	})
}
