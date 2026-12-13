// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/slidingsync"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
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

func TestPresenceFor(t *testing.T) {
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

type nopSyncer struct{}

func (nopSyncer) ProcessResponse(context.Context, *mautrix.RespSync, string) error { return nil }
func (nopSyncer) OnFailedSync(*mautrix.RespSync, error) (time.Duration, error)     { return 0, nil }
func (nopSyncer) GetFilterJSON(id.UserID) *mautrix.Filter                          { return nil }

func TestPresenceSyncerAppliesIdleToNextSync(t *testing.T) {
	s := &Service{}
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	p := &presenceSyncer{inner: nopSyncer{}, client: cli, desired: s.desiredPresence}

	s.idle.Store(true)
	if err := p.ProcessResponse(context.Background(), &mautrix.RespSync{}, ""); err != nil {
		t.Fatal(err)
	}
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Errorf("idle: SyncPresence = %q", cli.SyncPresence)
	}
	s.idle.Store(false)
	_, _ = p.OnFailedSync(nil, nil)
	if cli.SyncPresence != event.PresenceOnline {
		t.Errorf("active: SyncPresence = %q", cli.SyncPresence)
	}
}

func TestSetPrefsStoreSeedsInitialSyncPresence(t *testing.T) {
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	s := &Service{client: &hicli.HiClient{Client: cli}}
	prefs := config.DefaultPreferences()
	prefs.PresenceMode = config.PresenceAway
	ps := config.NewPrefsStore(t.TempDir(), prefs)

	s.SetPrefsStore(ps)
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
			UnstableFeatures: map[string]bool{slidingsync.UnstableFeature: true},
		}
		hc.SlidingCursors = &slidingsync.FileCursorStore{Path: filepath.Join(t.TempDir(), "sliding_sync.json")}
	}
	prefs := config.DefaultPreferences()
	prefs.PresenceMode = mode
	st := state.NewStore()
	st.Account.UserID = self
	s := &Service{
		client:           hc,
		store:            st,
		prefs:            config.NewPrefsStore(t.TempDir(), prefs),
		log:              zerolog.Nop(),
		onChange:         func() {},
		presenceFetched:  make(map[id.UserID]time.Time),
		presenceInflight: make(map[id.UserID]bool),
	}
	s.seedInitialPresence()
	t.Cleanup(s.stopPresenceLoop)
	return s
}

func TestFetchPresenceErrorHandling(t *testing.T) {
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
	const self = id.UserID("@me:example.org")
	var (
		mu       sync.Mutex
		failPut  bool
		lastBody presenceStatusRequest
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
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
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
	s.net = &netMeter{}
	s.store.WithLock(func(st *state.Store) {
		st.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", DMUserID: dmPeer}
	})
	s.mu.Lock()
	s.activeRoom = "!dm:example.org"
	s.mu.Unlock()

	// While system network is offline, pollSlidingPresence does no I/O.
	s.net.systemOffline.Store(true)
	s.pollSlidingPresence(t.Context())
	if selfPuts.Load() != 0 || peerGets.Load() != 0 {
		t.Fatalf("polled while offline: puts=%d peerGets=%d", selfPuts.Load(), peerGets.Load())
	}
	s.net.systemOffline.Store(false)

	// startPresence publishes immediately, fetches the active DM, and keeps ticking until stopped.
	s.startPresence(t.Context())
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && (selfPuts.Load() < 2 || peerGets.Load() < 2) {
		time.Sleep(10 * time.Millisecond)
	}
	if selfPuts.Load() < 2 || peerGets.Load() < 2 {
		t.Fatalf("loop did not keep refreshing: puts=%d peerGets=%d", selfPuts.Load(), peerGets.Load())
	}
	s.stopPresenceLoop()

	// Offline mode polls self via GET instead of sending keepalive PUTs.
	putsBefore := selfPuts.Load()
	getsBefore := selfGets.Load()
	s.prefs.Save(func(p *config.Preferences) { p.PresenceMode = config.PresenceOffline })
	s.mu.Lock()
	delete(s.presenceFetched, self)
	s.mu.Unlock()
	s.pollSlidingPresence(t.Context())
	if selfPuts.Load() != putsBefore || selfGets.Load() != getsBefore+1 {
		t.Fatalf("offline mode: puts %d->%d, selfGets %d->%d", putsBefore, selfPuts.Load(), getsBefore, selfGets.Load())
	}
}
