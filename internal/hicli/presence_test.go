// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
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
