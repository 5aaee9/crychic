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
	return s
}

func TestIsPresenceUnsupportedError(t *testing.T) {
	makeErr := func(status int, respErr *mautrix.RespError) error {
		return mautrix.HTTPError{
			Response:  &http.Response{StatusCode: status},
			RespError: respErr,
		}
	}
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"M_UNRECOGNIZED 404", makeErr(http.StatusNotFound, &mautrix.RespError{ErrCode: mautrix.MUnrecognized.ErrCode}), true},
		{"bare 404 without errcode", makeErr(http.StatusNotFound, nil), true},
		{"405 method not allowed", makeErr(http.StatusMethodNotAllowed, &mautrix.RespError{ErrCode: "M_UNRECOGNIZED"}), true},
		{"501 not implemented", makeErr(http.StatusNotImplemented, nil), true},
		{"404 M_NOT_FOUND", makeErr(http.StatusNotFound, &mautrix.RespError{ErrCode: mautrix.MNotFound.ErrCode}), false},
		{"403 M_FORBIDDEN", makeErr(http.StatusForbidden, &mautrix.RespError{ErrCode: mautrix.MForbidden.ErrCode}), false},
		{"500 internal error", makeErr(http.StatusInternalServerError, &mautrix.RespError{ErrCode: "M_UNKNOWN"}), false},
		{"429 rate limited", makeErr(http.StatusTooManyRequests, &mautrix.RespError{ErrCode: mautrix.MLimitExceeded.ErrCode}), false},
	} {
		if got := isPresenceUnsupportedError(tc.err); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFetchPresenceNotFoundDoesNotDisableOrDropBatch(t *testing.T) {
	const (
		self      = id.UserID("@me:example.org")
		missing   = id.UserID("@missing:remote.org")
		forbidden = id.UserID("@private:remote.org")
		alice     = id.UserID("@alice:example.org")
		bob       = id.UserID("@bob:example.org")
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/_matrix/client/v3/presence/" + string(missing) + "/status":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"Presence not found"}`))
		case "/_matrix/client/v3/presence/" + string(forbidden) + "/status":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"errcode":"M_FORBIDDEN","error":"Forbidden"}`))
		case "/_matrix/client/v3/presence/" + string(alice) + "/status":
			_, _ = w.Write([]byte(`{"presence":"online","status_msg":"hi"}`))
		case "/_matrix/client/v3/presence/" + string(bob) + "/status":
			_, _ = w.Write([]byte(`{"presence":"unavailable"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.fetchPresenceForUsers(t.Context(), []id.UserID{missing, forbidden, alice})

	if s.isPresenceUnsupported() {
		t.Fatal("per-user M_NOT_FOUND/M_FORBIDDEN marked presenceUnsupported")
	}
	s.store.WithRLock(func(st *state.Store) {
		if st.Presence[alice] != state.PresenceOnline || st.StatusMessages[alice] != "hi" {
			t.Fatalf("alice presence = %v %q, want online/hi", st.Presence[alice], st.StatusMessages[alice])
		}
	})

	// Subsequent fetches must continue working.
	s.fetchPresenceForUsers(t.Context(), []id.UserID{bob})
	s.store.WithRLock(func(st *state.Store) {
		if st.Presence[bob] != state.PresenceUnavailable {
			t.Fatalf("bob presence = %v, want unavailable", st.Presence[bob])
		}
	})
}

func TestFetchPresenceUnrecognizedDisablesFutureFetches(t *testing.T) {
	const (
		self  = id.UserID("@me:example.org")
		alice = id.UserID("@alice:example.org")
		bob   = id.UserID("@bob:example.org")
	)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.fetchPresenceForUsers(t.Context(), []id.UserID{alice})
	if !s.isPresenceUnsupported() {
		t.Fatal("M_UNRECOGNIZED did not mark presenceUnsupported")
	}
	before := calls.Load()
	s.fetchPresenceForUsers(t.Context(), []id.UserID{bob})
	if calls.Load() != before {
		t.Fatalf("expected no further requests after M_UNRECOGNIZED, got %d new", calls.Load()-before)
	}
}

func TestFetchPresenceTransientErrorDoesNotPoisonTTL(t *testing.T) {
	const (
		self  = id.UserID("@me:example.org")
		alice = id.UserID("@alice:example.org")
	)
	var attempt atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if attempt.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"boom"}`))
			return
		}
		_, _ = w.Write([]byte(`{"presence":"online"}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.fetchPresenceForUsers(t.Context(), []id.UserID{alice})
	s.fetchPresenceForUsers(t.Context(), []id.UserID{alice})
	s.store.WithRLock(func(st *state.Store) {
		if st.Presence[alice] != state.PresenceOnline {
			t.Fatalf("alice presence = %v, want online after retry", st.Presence[alice])
		}
	})
}

func TestFetchUserPresenceUsesShortTTL(t *testing.T) {
	const (
		self  = id.UserID("@me:example.org")
		alice = id.UserID("@alice:example.org")
	)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"presence":"online"}`))
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	s.mu.Lock()
	s.presenceFetched[alice] = time.Now().Add(-20 * time.Second)
	s.mu.Unlock()

	// Bulk fetch respects the 5-minute TTL.
	s.fetchPresenceForUsers(t.Context(), []id.UserID{alice})
	if calls.Load() != 0 {
		t.Fatalf("bulk fetch ignored TTL: calls = %d", calls.Load())
	}
	// Explicit single-user fetch refreshes after userPresenceTTL.
	s.FetchUserPresence(t.Context(), alice)
	if calls.Load() != 1 {
		t.Fatalf("FetchUserPresence calls = %d, want 1", calls.Load())
	}
}

func TestPublishPresenceNotFoundFallbackAndRefreshRollback(t *testing.T) {
	const self = id.UserID("@me:example.org")
	var (
		mu       sync.Mutex
		failPut  bool
		lastBody presenceStatusRequest
		putCount int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"No presence"}`))
		case http.MethodPut:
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
		}
	}))
	defer srv.Close()

	s := newPresenceTestService(t, srv.URL, self, config.PresenceAutomatic, false)
	if err := s.publishPresence(t.Context(), event.PresenceOnline, nil); err != nil {
		t.Fatalf("publishPresence on GET M_NOT_FOUND: %v", err)
	}
	mu.Lock()
	if putCount != 1 || lastBody.Presence != event.PresenceOnline || lastBody.StatusMsg != "" {
		t.Fatalf("putCount=%d body=%+v", putCount, lastBody)
	}
	failPut = true
	mu.Unlock()

	// A failed refreshPresence must roll back lastPresence so a later retry works.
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

	mu.Lock()
	failPut = false
	mu.Unlock()
	s.refreshPresence()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := putCount
		body := lastBody
		mu.Unlock()
		if n == 2 && body.Presence == event.PresenceUnavailable {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("retry after refreshPresence rollback did not publish unavailable")
}

func TestSyncInitialPresenceOnSlidingSync(t *testing.T) {
	const (
		self  = id.UserID("@me:example.org")
		alice = id.UserID("@alice:example.org")
	)
	for _, tc := range []struct {
		name       string
		mode       config.PresenceMode
		wantPut    bool
		wantSelf   state.PresenceState
		wantGetCnt int
	}{
		{name: "automatic publishes online and skips redundant self GET", mode: config.PresenceAutomatic, wantPut: true, wantSelf: state.PresenceOnline, wantGetCnt: 1},
		{name: "offline mode skips PUT and fetches server state", mode: config.PresenceOffline, wantPut: false, wantSelf: state.PresenceOffline, wantGetCnt: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				mu      sync.Mutex
				puts    []presenceStatusRequest
				selfGet int
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/_matrix/client/v3/presence/" + string(self) + "/status":
					if r.Method == http.MethodGet {
						mu.Lock()
						selfGet++
						mu.Unlock()
						_, _ = w.Write([]byte(`{"presence":"offline","status_msg":"lunch"}`))
						return
					}
					var req presenceStatusRequest
					_ = json.NewDecoder(r.Body).Decode(&req)
					mu.Lock()
					puts = append(puts, req)
					mu.Unlock()
					_, _ = w.Write([]byte(`{}`))
				case "/_matrix/client/v3/presence/" + string(alice) + "/status":
					_, _ = w.Write([]byte(`{"presence":"online"}`))
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()

			s := newPresenceTestService(t, srv.URL, self, tc.mode, true)
			s.store.WithLock(func(st *state.Store) {
				st.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", DMUserID: alice}
			})
			s.syncInitialPresence(t.Context())

			mu.Lock()
			gotPuts := append([]presenceStatusRequest(nil), puts...)
			gotSelfGet := selfGet
			mu.Unlock()

			if (len(gotPuts) > 0) != tc.wantPut {
				t.Fatalf("puts = %+v, wantPut = %v", gotPuts, tc.wantPut)
			}
			if tc.wantPut && (gotPuts[0].Presence != event.PresenceOnline || gotPuts[0].StatusMsg != "lunch") {
				t.Fatalf("put = %+v, want online with preserved status_msg", gotPuts[0])
			}
			if gotSelfGet != tc.wantGetCnt {
				t.Fatalf("self GET count = %d, want %d", gotSelfGet, tc.wantGetCnt)
			}
			s.store.WithRLock(func(st *state.Store) {
				if st.Presence[self] != tc.wantSelf {
					t.Errorf("self presence = %v, want %v", st.Presence[self], tc.wantSelf)
				}
				if st.Presence[alice] != state.PresenceOnline {
					t.Errorf("alice presence = %v, want online", st.Presence[alice])
				}
			})
		})
	}
}
