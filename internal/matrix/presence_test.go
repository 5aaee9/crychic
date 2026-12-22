// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/msc"
	"crychic/internal/state"
)

func TestPresenceFor(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		mode config.PresenceMode
		idle bool
		want event.Presence
	}{
		{config.PresenceAutomatic, false, event.PresenceOnline},
		{config.PresenceAutomatic, true, event.PresenceUnavailable},
		{config.PresenceOnline, true, event.PresenceOnline},
		{config.PresenceAway, false, event.PresenceUnavailable},
		{config.PresenceOffline, false, event.PresenceOffline},
	} {
		if got := presenceFor(tc.mode, tc.idle); got != tc.want {
			t.Errorf("presenceFor(%q, %v) = %q, want %q", tc.mode, tc.idle, got, tc.want)
		}
	}
}

func TestApplyPresenceLocked(t *testing.T) {
	t.Parallel()
	const alice = id.UserID("@alice:example.org")
	st := state.NewStore()

	if !applyPresenceLocked(st, alice, event.PresenceUnavailable, "away for lunch") {
		t.Fatal("first update reported no change")
	}
	if st.Presence[alice] != state.PresenceUnavailable || st.StatusMessages[alice] != "away for lunch" {
		t.Fatalf("got %v %q", st.Presence[alice], st.StatusMessages[alice])
	}
	if applyPresenceLocked(st, alice, event.PresenceUnavailable, "away for lunch") {
		t.Error("identical update reported a change")
	}
	if !applyPresenceLocked(st, alice, event.PresenceOnline, "") {
		t.Fatal("clearing update reported no change")
	}
	if _, ok := st.StatusMessages[alice]; ok || st.Presence[alice] != state.PresenceOnline {
		t.Errorf("status not cleared: %v %q", st.Presence[alice], st.StatusMessages[alice])
	}
	if applyPresenceLocked(st, alice, event.Presence("busy"), "meeting") {
		t.Error("unknown presence value applied")
	}
	if st.StatusMessages[alice] != "" {
		t.Error("status from unknown presence value stored")
	}
}

func TestSyncAppliesIdleToNextSync(t *testing.T) {
	t.Parallel()
	s, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	cli := s.client.Client
	s.idle.Store(true)
	cli.Syncer.OnFailedSync(nil, mautrix.MUnknownToken)
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Errorf("idle: SyncPresence = %q", cli.SyncPresence)
	}
	s.idle.Store(false)
	cli.Syncer.OnFailedSync(nil, mautrix.MUnknownToken)
	if cli.SyncPresence != event.PresenceOnline {
		t.Errorf("active: SyncPresence = %q", cli.SyncPresence)
	}
}

func TestSetAccountPrefsStoreSeedsInitialSyncPresence(t *testing.T) {
	t.Parallel()
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	s := &Service{client: &hicli.HiClient{Client: cli}}
	prefs := config.DefaultAccountPreferences()
	prefs.PresenceMode = config.PresenceAway
	ps := configtest.AccountPrefsStore(t, t.TempDir(), "acc", prefs)

	s.SetAccountPrefsStore(ps)
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Fatalf("SyncPresence = %q, want unavailable", cli.SyncPresence)
	}
	if got, _ := s.lastPresence.Load().(event.Presence); got != event.PresenceUnavailable {
		t.Fatalf("lastPresence = %q, want unavailable", got)
	}
}

func newPresenceTestService(t *testing.T, serverURL string, self id.UserID, mode config.PresenceMode, sliding bool) *Service {
	t.Helper()
	cli, err := mautrix.NewClient(serverURL, self, "tok")
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cli.DefaultHTTPRetries = 0
	hc := &hicli.HiClient{
		Client:  cli,
		Account: &database.Account{UserID: self, DeviceID: "DEV", HomeserverURL: serverURL},
	}
	if sliding {
		cli.SpecVersions = &mautrix.RespVersions{
			UnstableFeatures: map[string]bool{msc.SlidingSyncFeature.UnstableFlag: true},
		}
	}
	prefs := config.DefaultAccountPreferences()
	prefs.PresenceMode = mode
	prefsStore := configtest.AccountPrefsStore(t, t.TempDir(), "acc", prefs)
	st := state.NewStore()
	st.Account.UserID = self
	s := &Service{
		client:           hc,
		store:            st,
		prefs:            prefsStore,
		log:              zerolog.Nop(),
		onChange:         func() {},
		presenceFetched:  make(map[id.UserID]time.Time),
		presenceInflight: make(map[id.UserID]bool),
	}
	hc.SyncHooks.Presence = s.ingestPresence
	hc.SyncHooks.PresencePublished = func(p event.Presence) { s.lastPresence.Store(p) }
	s.seedInitialPresence()
	t.Cleanup(func() {
		s.stopPresenceLoop()
		s.stopPresenceRetry(true)
		prefsStore.Flush()
	})
	return s
}

func TestFetchPresenceErrorHandling(t *testing.T) {
	t.Parallel()
	const (
		self      = id.UserID("@me:example.org")
		missing   = id.UserID("@missing:remote.org")
		forbidden = id.UserID("@private:remote.org")
		alice     = id.UserID("@alice:example.org")
		flaky     = id.UserID("@flaky:example.org")
	)
	var flakyCalls atomic.Int32
	var unrec atomic.Bool
	var totalCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		totalCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if unrec.Load() {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized"}`))
			return
		}
		switch r.URL.Path {
		case "/_matrix/client/v3/presence/" + string(missing) + "/status":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"Not found"}`))
		case "/_matrix/client/v3/presence/" + string(forbidden) + "/status":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"Forbidden"}`))
		case "/_matrix/client/v3/presence/" + string(alice) + "/status":
			_, _ = w.Write([]byte(`{"presence":"online","status_msg":"hi"}`))
		case "/_matrix/client/v3/presence/" + string(flaky) + "/status":
			if flakyCalls.Add(1) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"boom"}`))
				return
			}
			_, _ = w.Write([]byte(`{"presence":"unavailable"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	// Per-user 404 M_NOT_FOUND / 403 M_FORBIDDEN / transient 500 must not disable presence or drop batch updates.
	s.fetchPresenceForUsers(t.Context(), []id.UserID{missing, forbidden, alice, flaky})
	if s.isPresenceUnsupported() {
		t.Fatal("per-user error marked presenceUnsupported")
	}
	s.store.WithRLock(func(st *state.Store) {
		if st.Presence[alice] != state.PresenceOnline || st.StatusMessages[alice] != "hi" {
			t.Fatalf("alice = %v %q, want online/hi", st.Presence[alice], st.StatusMessages[alice])
		}
	})

	// Transient 500 must not poison TTL, so an immediate retry succeeds.
	s.fetchPresenceForUsers(t.Context(), []id.UserID{flaky})
	s.store.WithRLock(func(st *state.Store) {
		if st.Presence[flaky] != state.PresenceUnavailable {
			t.Fatalf("flaky = %v, want unavailable after retry", st.Presence[flaky])
		}
	})

	// M_UNRECOGNIZED disables future fetches.
	unrec.Store(true)
	s.fetchPresenceForUsers(t.Context(), []id.UserID{"@other:example.org"})
	if !s.isPresenceUnsupported() {
		t.Fatal("M_UNRECOGNIZED did not mark presenceUnsupported")
	}
	before := totalCalls.Load()
	s.fetchPresenceForUsers(t.Context(), []id.UserID{"@another:example.org"})
	if totalCalls.Load() != before {
		t.Fatalf("expected no requests after M_UNRECOGNIZED, got %d", totalCalls.Load()-before)
	}
}

func TestPublishPresenceFallbackAndRollback(t *testing.T) {
	t.Parallel()
	const self = id.UserID("@me:example.org")
	var (
		mu       sync.Mutex
		failPut  bool
		lastBody struct {
			Presence  event.Presence `json:"presence"`
			StatusMsg string         `json:"status_msg"`
		}
		putCount int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"No presence"}`))
			return
		}
		mu.Lock()
		fail := failPut
		if !fail {
			_ = json.UnmarshalRead(r.Body, &lastBody)
			putCount++
		}
		mu.Unlock()
		if fail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"transient"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	if err := s.publishPresence(t.Context(), event.PresenceOnline, nil); err != nil {
		t.Fatalf("publishPresence on GET M_NOT_FOUND: %v", err)
	}
	mu.Lock()
	if putCount != 1 || lastBody.Presence != event.PresenceOnline || lastBody.StatusMsg != "" {
		mu.Unlock()
		t.Fatalf("putCount=%d body=%+v", putCount, lastBody)
	}
	failPut = true
	mu.Unlock()

	// Failed refreshPresence rolls back lastPresence so a later retry publishes.
	s.SetIdle(true)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got, _ := s.lastPresence.Load().(event.Presence); got == event.PresenceOnline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, _ := s.lastPresence.Load().(event.Presence); got != event.PresenceOnline {
		t.Fatalf("lastPresence = %q, want rollback to online", got)
	}
}

func TestSlidingPresenceLoopAndOfflineMode(t *testing.T) {
	t.Parallel()
	const (
		self   = id.UserID("@me:example.org")
		dmPeer = id.UserID("@alice:example.org")
	)
	var (
		selfPuts atomic.Int32
		selfGets atomic.Int32
		peerGets atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_matrix/client/v3/presence/" + string(self) + "/status":
			if r.Method == http.MethodGet {
				selfGets.Add(1)
				_, _ = w.Write([]byte(`{"presence":"online","status_msg":"lunch"}`))
				return
			}
			selfPuts.Add(1)
			_, _ = w.Write([]byte(`{}`))
		case "/_matrix/client/v3/presence/" + string(dmPeer) + "/status":
			peerGets.Add(1)
			_, _ = w.Write([]byte(`{"presence":"online"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Non-sliding-sync service does not start the periodic loop.
	v3 := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	v3.presencePollInterval = 15 * time.Millisecond
	v3.startPresenceLoop()
	v3.presencePollMu.Lock()
	v3Started := v3.presencePollCancel != nil
	v3.presencePollMu.Unlock()
	if v3Started {
		t.Fatal("presence loop started for non-sliding-sync service")
	}

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, true)
	s.presencePollInterval = 20 * time.Millisecond
	s.initFeatures()
	s.conn.StartMeter()
	t.Cleanup(s.conn.Stop)
	s.store.WithLock(func(st *state.Store) {
		st.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", DMUserID: dmPeer}
	})
	s.mu.Lock()
	s.activeRoom = "!dm:example.org"
	s.mu.Unlock()

	// While system network is offline, pollSlidingPresence does no I/O.
	s.conn.NetworkChanged(false, false)
	s.pollSlidingPresence(t.Context())
	if selfPuts.Load() != 0 || peerGets.Load() != 0 {
		t.Fatalf("polled while offline: puts=%d peerGets=%d", selfPuts.Load(), peerGets.Load())
	}
	s.conn.NetworkChanged(true, false)

	// startPresence fetches the active DM and keeps ticking until stopped,
	// skipping GET self so it cannot race with hicli's keepalive PUT.
	s.startPresence(t.Context())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && peerGets.Load() < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	if peerGets.Load() < 2 || selfPuts.Load() != 0 || selfGets.Load() != 0 {
		t.Fatalf("unexpected loop activity: puts=%d selfGets=%d peerGets=%d", selfPuts.Load(), selfGets.Load(), peerGets.Load())
	}
	s.stopPresenceLoop()

	// Offline mode polls self via GET instead of sending keepalive PUTs.
	putsBefore := selfPuts.Load()
	getsBefore := selfGets.Load()
	s.prefs.Save(func(p *config.AccountPreferences) { p.PresenceMode = config.PresenceOffline })
	s.mu.Lock()
	delete(s.presenceFetched, self)
	s.mu.Unlock()
	s.pollSlidingPresence(t.Context())
	if selfPuts.Load() != putsBefore || selfGets.Load() != getsBefore+1 {
		t.Fatalf("offline mode: puts %d->%d, selfGets %d->%d", putsBefore, selfPuts.Load(), getsBefore, selfGets.Load())
	}
}

func TestEndedSessionPausesPresence(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		const (
			self   = id.UserID("@me:example.org")
			dmPeer = id.UserID("@alice:example.org")
		)
		var requests atomic.Int32
		srv := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"presence":"online"}`))
		}))
		s := newPresenceTestService(t, "http://matrix.example.org", self, config.PresenceAutomatic, true)
		s.client.Client.Client = srv.Client()
		s.presencePollInterval = 10 * time.Millisecond
		s.store.WithLock(func(st *state.Store) {
			st.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", DMUserID: dmPeer}
		})
		s.mu.Lock()
		s.activeRoom = "!dm:example.org"
		s.mu.Unlock()
		s.SetSessionExpiredHandler(func(context.Context, id.UserID) error { return nil })
		s.startPresence(t.Context())

		if err := s.handleSessionExpired(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Let a poll already in flight finish before counting.
		synctest.Wait()
		before := requests.Load()
		s.SetIdle(true)
		s.startPresence(t.Context())
		time.Sleep(50 * time.Millisecond)
		if n := requests.Load() - before; n != 0 {
			t.Fatalf("%d presence requests with an ended session", n)
		}

		// Signing in again resumes polling.
		s.sessionEnded.Store(false)
		s.startPresence(t.Context())
		time.Sleep(50 * time.Millisecond)
		s.stopPresenceLoop()
		if requests.Load() == before {
			t.Fatal("presence did not resume after signing in again")
		}
	})
}

func TestIngestPresenceStampsTTLAndSurvivesClearState(t *testing.T) {
	t.Parallel()
	const self = id.UserID("@me:example.org")
	var gets atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gets.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"presence":"offline"}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.ingestPresence([]*event.Event{{
		Sender: self,
		Type:   event.EphemeralEventPresence,
		Content: event.Content{
			Parsed: &event.PresenceEventContent{
				Presence:      event.PresenceOnline,
				StatusMessage: "working",
			},
		},
	}})

	// Freshly ingested presence satisfies TTL so fetchInitialPresence does not overwrite it.
	s.fetchInitialPresence(t.Context())
	if gets.Load() != 0 {
		t.Fatalf("fetchInitialPresence issued %d GETs after ingestPresence", gets.Load())
	}

	// ClearState room reload preserves known presence and status messages.
	svc, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	svc.ingestPresence([]*event.Event{{
		Sender: self,
		Type:   event.EphemeralEventPresence,
		Content: event.Content{
			Parsed: &event.PresenceEventContent{
				Presence:      event.PresenceOnline,
				StatusMessage: "working",
			},
		},
	}})
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	svc.store.WithRLock(func(st *state.Store) {
		if st.Presence[self] != state.PresenceOnline || st.StatusMessages[self] != "working" {
			t.Fatalf("after ClearState: presence=%v status=%q", st.Presence[self], st.StatusMessages[self])
		}
	})
}

func TestRefreshPresenceRateLimitConverges(t *testing.T) {
	t.Parallel()
	const self = id.UserID("@me:example.org")
	var (
		mu       sync.Mutex
		putCount int
		lastSent event.Presence
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"presence":"online","status_msg":""}`))
			return
		}
		var body struct {
			Presence event.Presence `json:"presence"`
		}
		_ = json.UnmarshalRead(r.Body, &body)
		mu.Lock()
		putCount++
		n := putCount
		if n > 1 {
			lastSent = body.Presence
		}
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":40}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	// Configure high client retries to verify refreshPresence disables mautrix retries.
	s.client.Client.DefaultHTTPRetries = 4
	s.client.Client.DefaultHTTPBackoff = 500 * time.Millisecond

	s.SetIdle(true)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := putCount == 2 && lastSent == event.PresenceUnavailable
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	gotCount, gotSent := putCount, lastSent
	mu.Unlock()
	if gotCount != 2 || gotSent != event.PresenceUnavailable {
		t.Fatalf("got putCount=%d lastSent=%q, want 2 and unavailable", gotCount, gotSent)
	}
	if got, _ := s.lastPresence.Load().(event.Presence); got != event.PresenceUnavailable {
		t.Fatalf("lastPresence = %q, want unavailable", got)
	}
}

func TestPublishOfflineNoRetryAndSkipsCooldownOrOffline(t *testing.T) {
	t.Parallel()
	const self = id.UserID("@me:example.org")
	var puts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"presence":"online","status_msg":""}`))
			return
		}
		puts.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests","retry_after_ms":60000}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.client.Client.DefaultHTTPRetries = 4
	s.client.Client.DefaultHTTPBackoff = 30 * time.Second

	start := time.Now()
	s.publishOffline(t.Context())
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Fatalf("publishOffline waited %v, expected no retry backoff", elapsed)
	}
	if got := puts.Load(); got != 1 {
		t.Fatalf("publishOffline puts = %d, want 1", got)
	}
	if s.client.PresenceRetryAfter() <= 0 {
		t.Fatal("expected active cooldown after 429")
	}

	// A second publishOffline during cooldown skips the PUT entirely.
	s.publishOffline(t.Context())
	if got := puts.Load(); got != 1 {
		t.Fatalf("publishOffline during cooldown sent PUT: puts=%d, want 1", got)
	}

	// A service already in offline mode skips publishOffline without any request.
	offlineSvc := newPresenceTestService(t, srv.URL, self, config.PresenceOffline, false)
	offlineSvc.publishOffline(t.Context())
	if got := puts.Load(); got != 1 {
		t.Fatalf("offline mode publishOffline sent PUT: puts=%d, want 1", got)
	}
}
