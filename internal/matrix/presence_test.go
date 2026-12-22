// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/msc"
	"crychic/internal/state"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestSyncAppliesIdleToNextSync(t *testing.T) {
	t.Parallel()
	s, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	cli := s.client.Client
	s.presence.SetIdle(true)
	cli.Syncer.OnFailedSync(nil, mautrix.MUnknownToken)
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Errorf("idle: SyncPresence = %q", cli.SyncPresence)
	}
	s.presence.SetIdle(false)
	cli.Syncer.OnFailedSync(nil, mautrix.MUnknownToken)
	if cli.SyncPresence != event.PresenceOnline {
		t.Errorf("active: SyncPresence = %q", cli.SyncPresence)
	}
}

func TestSetAccountPrefsStoreSeedsInitialSyncPresence(t *testing.T) {
	t.Parallel()
	cli := &mautrix.Client{SyncPresence: event.PresenceOnline}
	s := &Service{client: &hicli.HiClient{Client: cli}}
	s.initFeatures()
	prefs := config.DefaultAccountPreferences()
	prefs.PresenceMode = config.PresenceAway
	ps := configtest.AccountPrefsStore(t, t.TempDir(), "acc", prefs)

	s.SetAccountPrefsStore(ps)
	if cli.SyncPresence != event.PresenceUnavailable {
		t.Fatalf("SyncPresence = %q, want unavailable", cli.SyncPresence)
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
		cli, err := mautrix.NewClient("http://matrix.example.org", self, "tok")
		if err != nil {
			t.Fatal(err)
		}
		cli.Client = srv.Client()
		cli.SpecVersions = &mautrix.RespVersions{
			UnstableFeatures: map[string]bool{msc.SlidingSyncFeature.UnstableFlag: true},
		}
		s := &Service{
			client: &hicli.HiClient{Client: cli, Account: &database.Account{UserID: self, DeviceID: "DEV"}},
			store:  state.NewStore(),
			prefs:  configtest.AccountPrefsStore(t, t.TempDir(), "acc", config.DefaultAccountPreferences()),
		}
		s.initFeatures()
		s.store.WithLock(func(st *state.Store) {
			st.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", DMUserID: dmPeer}
		})
		s.view.room = "!dm:example.org"
		s.SetSessionExpiredHandler(func(context.Context, id.UserID) error { return nil })
		s.presence.Start(t.Context())

		if err := s.handleSessionExpired(t.Context()); err != nil {
			t.Fatal(err)
		}
		// Let a poll already in flight finish before counting.
		synctest.Wait()
		before := requests.Load()
		s.presence.SetIdle(true)
		s.presence.Start(t.Context())
		time.Sleep(time.Minute)
		if n := requests.Load() - before; n != 0 {
			t.Fatalf("%d presence requests with an ended session", n)
		}

		// Signing in again resumes polling.
		s.sessionEnded.Store(false)
		s.presence.Start(t.Context())
		time.Sleep(time.Minute)
		s.presence.Stop(true)
		if requests.Load() == before {
			t.Fatal("presence did not resume after signing in again")
		}
	})
}

func TestPresenceSurvivesClearState(t *testing.T) {
	t.Parallel()
	const self = id.UserID("@me:example.org")
	// A ClearState room reload preserves known presence and status messages.
	svc, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	svc.presence.Ingest([]*event.Event{{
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

func TestSetTypingRespectsPrivacyPreference(t *testing.T) {
	t.Parallel()
	type typingReq struct {
		Typing  bool  `json:"typing"`
		Timeout int64 `json:"timeout"`
	}

	reqs := make(chan typingReq, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req typingReq
		_ = json.Unmarshal(body, &req)
		reqs <- req
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}

	const roomID = id.RoomID("!typing:example.org")
	ctx := context.Background()

	// When disabled from the start, neither typing=true nor typing=false sends a request.
	disabledPrefs := config.DefaultAccountPreferences()
	disabledPrefs.DisableTypingNotifications = true
	psDisabled := config.NewAccountPrefsStore(nil, "", disabledPrefs)
	svcDisabled := &Service{
		client: &hicli.HiClient{
			Client:  cli,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}
	svcDisabled.initFeatures()
	svcDisabled.SetAccountPrefsStore(psDisabled)
	svcDisabled.presence.SetTyping(ctx, roomID, true)
	svcDisabled.presence.SetTyping(ctx, roomID, false)
	select {
	case got := <-reqs:
		t.Fatalf("unexpected typing request while disabled: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}

	// When enabled, SetTyping(true) sends typing=true; disabling while active clears it once,
	// and subsequent SetTyping calls send nothing.
	ps := config.NewAccountPrefsStore(nil, "", config.DefaultAccountPreferences())
	svc := &Service{
		client: &hicli.HiClient{
			Client:  cli,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}
	svc.initFeatures()
	svc.SetAccountPrefsStore(ps)

	svc.presence.SetTyping(ctx, roomID, true)
	select {
	case got := <-reqs:
		if !got.Typing || got.Timeout != 15_000 {
			t.Fatalf("typing start = %+v, want typing=true timeout=15000", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for typing=true request")
	}

	ps.Save(func(p *config.AccountPreferences) { p.DisableTypingNotifications = true })
	select {
	case got := <-reqs:
		if got.Typing {
			t.Fatalf("expected typing=false when disabling active typing, got %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for typing=false cleanup request")
	}

	svc.presence.SetTyping(ctx, roomID, true)
	svc.presence.SetTyping(ctx, roomID, false)
	select {
	case got := <-reqs:
		t.Fatalf("unexpected typing request after disabling: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}
