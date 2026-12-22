// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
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

// keepaliveServer answers /v3/sync and fails the test on any other request, so
// a keepalive can neither write nor clear the status message.
type keepaliveServer struct {
	mu        sync.Mutex
	reports   []event.Presence
	limitNext bool
}

func (s *keepaliveServer) handler(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/_matrix/client/v3/sync" {
			t.Errorf("keepalive sent %s %s", r.Method, r.URL.Path)
		}
		// A since token would make the homeserver delete undelivered to-device events.
		if q.Has("since") {
			t.Errorf("keepalive sent since=%q", q.Get("since"))
		}
		if q.Get("timeout") != "0" || q.Get("filter") != toDevicePollFilter {
			t.Errorf("keepalive query = %v", q)
		}
		s.mu.Lock()
		s.reports = append(s.reports, event.Presence(q.Get("set_presence")))
		limited := s.limitNext
		s.limitNext = false
		s.mu.Unlock()
		if limited {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":4000}`))
			return
		}
		_, _ = w.Write([]byte(`{"next_batch":"s1","to_device":{"events":[{"type":"m.room_key_request","sender":"@alice:example.org","content":{}}]}}`))
	}
}

func (s *keepaliveServer) seen() []event.Presence {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.reports)
}

func newKeepaliveClient(t *testing.T, s *keepaliveServer, desired func() event.Presence) *HiClient {
	t.Helper()
	const self = id.UserID("@me:example.org")
	srv := httptest.NewTestServer(t, s.handler(t))
	cli, err := mautrix.NewClient("http://matrix.example.org", self, "tok")
	if err != nil {
		t.Fatal(err)
	}
	cli.Client = srv.Client()
	return &HiClient{
		Client:       cli,
		Account:      &database.Account{UserID: self, DeviceID: "DEV", HomeserverURL: "http://matrix.example.org", NextBatch: "s0"},
		presenceWake: make(chan struct{}, 1),
		SyncHooks:    SyncHooks{DesiredPresence: desired},
	}
}

func TestSlidingPresenceKeepalive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var srv keepaliveServer
		var desired atomic.Value
		desired.Store(event.PresenceOnline)
		hc := newKeepaliveClient(t, &srv, func() event.Presence { return desired.Load().(event.Presence) })
		expect := func(when string, want ...event.Presence) {
			t.Helper()
			synctest.Wait()
			if got := srv.seen(); !slices.Equal(got, want) {
				t.Fatalf("%s: reports = %v, want %v", when, got, want)
			}
		}

		hc.slidingFailing.Store(true)
		if _, err := hc.keepalivePresenceOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		expect("while sync fails")
		hc.slidingFailing.Store(false)

		desired.Store(event.PresenceOffline)
		if _, err := hc.keepalivePresenceOnce(t.Context()); err != nil {
			t.Fatal(err)
		}
		expect("while offline")
		desired.Store(event.PresenceOnline)

		stop := hc.startSlidingPresenceKeepalive(t.Context())
		defer stop()
		expect("at start", event.PresenceOnline)

		// A change waits out the gap, and does not wait for the next tick.
		time.Sleep(time.Second)
		desired.Store(event.PresenceUnavailable)
		hc.PresenceChanged()
		time.Sleep(presenceReportGap - 2*time.Second)
		expect("within the gap", event.PresenceOnline)
		time.Sleep(time.Second)
		expect("after the gap", event.PresenceOnline, event.PresenceUnavailable)

		// An idle device keeps reporting, or the homeserver shows it offline.
		time.Sleep(slidingPresenceInterval)
		expect("while idle", event.PresenceOnline, event.PresenceUnavailable, event.PresenceUnavailable)

		hc.MarkPresenceUnsupported()
		time.Sleep(2 * slidingPresenceInterval)
		expect("once unsupported", event.PresenceOnline, event.PresenceUnavailable, event.PresenceUnavailable)
		if hc.Account.NextBatch != "s0" {
			t.Fatalf("keepalive moved NextBatch to %q", hc.Account.NextBatch)
		}
	})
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
		var srv keepaliveServer
		hc := newKeepaliveClient(t, &srv, func() event.Presence { return event.PresenceOnline })

		// A presence sent just before defers the first report.
		hc.presenceSent(event.PresenceOnline)
		srv.limitNext = true
		stop := hc.startSlidingPresenceKeepalive(t.Context())
		defer stop()
		time.Sleep(slidingPresenceInterval - time.Second)
		synctest.Wait()
		if got := len(srv.seen()); got != 0 {
			t.Fatalf("keepalive did not defer after a recent publish: reports=%d", got)
		}

		// The next report hits 429, waits retry_after_ms, and clears the cooldown.
		time.Sleep(time.Second)
		synctest.Wait()
		if got := len(srv.seen()); got != 1 || hc.PresenceRetryAfter() != 4*time.Second {
			t.Fatalf("reports=%d cooldown=%v, want 1 and 4s", got, hc.PresenceRetryAfter())
		}
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if got := len(srv.seen()); got != 2 || hc.PresenceRetryAfter() != 0 {
			t.Fatalf("reports=%d cooldown=%v, want 2 and 0", got, hc.PresenceRetryAfter())
		}
	})
}
