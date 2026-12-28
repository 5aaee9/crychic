// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/custody"
	"crychic/internal/hicli"
	"crychic/internal/hicli/database"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

// missedSync answers the sync after "s1" with a message the account missed.
const missedSync = `{
	"next_batch": "s2",
	"account_data": {"events": [{"type": "m.push_rules", "content": {"global": {"underride": [{
		"rule_id": ".m.rule.message", "default": true, "enabled": true, "actions": ["notify"],
		"conditions": [{"kind": "event_match", "key": "type", "pattern": "m.room.message"}]
	}]}}}]},
	"rooms": {"join": {"!band:example.org": {
		"state": {"events": [
			{"type": "m.room.create", "state_key": "", "sender": "@bob:example.org", "event_id": "$create", "origin_server_ts": 1, "content": {"room_version": "11"}},
			{"type": "m.room.name", "state_key": "", "sender": "@bob:example.org", "event_id": "$name", "origin_server_ts": 1, "content": {"name": "Band"}},
			{"type": "m.room.member", "state_key": "@bob:example.org", "sender": "@bob:example.org", "event_id": "$join", "origin_server_ts": 1, "content": {"membership": "join", "displayname": "Bob"}}
		]},
		"timeline": {"events": [
			{"type": "m.room.message", "sender": "@bob:example.org", "event_id": "$missed", "origin_server_ts": 2, "content": {"msgtype": "m.text", "body": "Rehearsal at six"}}
		]}
	}}}
}`

// backlogServer has missedSync for an account that was last synced at "s1".
type backlogServer struct {
	*httptest.Server
	mu    sync.Mutex
	syncs []url.Values
	other []string
}

func newBacklogServer(t *testing.T) *backlogServer {
	t.Helper()
	s := &backlogServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if writeMinimalPostLoginStub(w, r) {
			return
		}
		q := r.URL.Query()
		if r.URL.Path != "/_matrix/client/v3/sync" {
			s.mu.Lock()
			s.other = append(s.other, r.Method+" "+r.URL.Path)
			s.mu.Unlock()
			fmt.Fprint(w, "{}")
			return
		}
		s.mu.Lock()
		s.syncs = append(s.syncs, q)
		s.mu.Unlock()
		switch {
		case q.Get("since") == "s1":
			fmt.Fprint(w, missedSync)
			return
		case q.Get("timeout") != "0":
			<-r.Context().Done()
		}
		fmt.Fprintf(w, `{"next_batch": %q}`, q.Get("since"))
	}))
	t.Cleanup(s.Close)
	return s
}

type notificationList struct {
	mu  sync.Mutex
	got []Notification
}

func (l *notificationList) OnAccountNotification(n Notification) {
	l.mu.Lock()
	l.got = append(l.got, n)
	l.mu.Unlock()
}

func (l *notificationList) OnAccountNotificationsDismissed(string, id.RoomID) {}

// reopenableAccounts leaves the accounts a and b as a window that closed does,
// and returns what opens them again.
func reopenableAccounts(t *testing.T, prepare func(m *AccountManager)) func() *AccountManager {
	t.Helper()
	m, keys := loadedAccounts(t)
	prepare(m)
	m.FlushAndStop()
	return func() *AccountManager { return unopenedAccounts(t, m, keys) }
}

func unopenedAccounts(t *testing.T, old *AccountManager, keys *secretstoretest.Faulty) *AccountManager {
	t.Helper()
	m := NewAccountManager(old.baseDirs, old.globalPrefs, zerolog.Nop(), keys)
	t.Cleanup(m.FlushAndStop)
	return m
}

func openAccountIDs(m *AccountManager) []string {
	var ids []string
	for _, s := range m.Sessions() {
		ids = append(ids, s.ID)
	}
	return ids
}

func TestUnattendedAccountNotifiesOfMissedMessages(t *testing.T) {
	t.Parallel()
	srv := newBacklogServer(t)
	reopen := reopenableAccounts(t, func(m *AccountManager) {
		m.Session("b").Prefs.SetNotificationsEnabled(false)
		// A guest needs no verification to sync.
		if err := m.Session("a").Service.client.DB.Account.Put(t.Context(), &database.Account{
			UserID: "@a:example.org", DeviceID: "DEV", AccessToken: "token", HomeserverURL: srv.URL, NextBatch: "s1", IsGuest: true,
		}); err != nil {
			t.Fatal(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	run := func() []Notification {
		t.Helper()
		m, shown, since := reopen(), &notificationList{}, time.Now()
		if err := m.LoadUnattended(ctx); err != nil {
			t.Fatal(err)
		}
		if got := openAccountIDs(m); !slices.Equal(got, []string{"a"}) || m.AccountCount() != 2 {
			t.Fatalf("opened %v of %d accounts, want only the one that notifies", got, m.AccountCount())
		}
		m.SetNotificationHandler(shown)
		m.Start(ctx)
		if err := m.CatchUp(ctx, since); err != nil {
			t.Fatal(err)
		}
		m.FlushAndStop()
		return shown.got
	}

	got := run()
	if len(got) != 1 || got[0].RoomID != "!band:example.org" || got[0].RoomName != "Band" || got[0].AccountID != "a" || !got[0].Latest().Preview.HasContent() {
		t.Fatalf("notifications = %+v, want the missed message", got)
	}
	if got := run(); len(got) != 0 {
		t.Fatalf("the next run notified again: %+v", got)
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, q := range srv.syncs {
		if q.Get("set_presence") != "offline" {
			t.Errorf("sync with set_presence=%q makes the user look online", q.Get("set_presence"))
		}
	}
	if len(srv.other) > 0 {
		t.Errorf("requests besides sync: %v", srv.other)
	}
}

func TestLoadUnattendedLeavesChangesToTheWindow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	matrixDB := func(m *AccountManager) string { return filepath.Join(m.baseDirs.Data, "accounts", "a", "matrix.db") }
	table := hicli.DatabaseVersionChecks()[0]
	storedVersion := func(t *testing.T, path string) (version int) {
		t.Helper()
		db, err := sqlite.Open("file:" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.QueryRowContext(ctx, "SELECT version FROM "+table.Table).Scan(&version); err != nil {
			t.Fatal(err)
		}
		return version
	}

	t.Run("database upgrade", func(t *testing.T) {
		t.Parallel()
		m := reopenableAccounts(t, func(*AccountManager) {})()
		db, err := sqlite.Open("file:" + matrixDB(m))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, "UPDATE "+table.Table+" SET version = version - 1, compat = compat - 1"); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if err := m.LoadUnattended(ctx); !errors.Is(err, ErrNeedsWindow) {
			t.Fatalf("LoadUnattended() = %v, want ErrNeedsWindow", err)
		}
		if got := storedVersion(t, matrixDB(m)); got != table.MaxSupported-1 {
			t.Fatalf("matrix.db is at v%d, want it left at v%d", got, table.MaxSupported-1)
		}
		if got := openAccountIDs(m); len(got) != 0 {
			t.Fatalf("opened %v", got)
		}
	})
	t.Run("encryption change", func(t *testing.T) {
		t.Parallel()
		m := reopenableAccounts(t, func(m *AccountManager) {
			if err := m.globalPrefs.DB().SetDatabaseMode(ctx, "b", string(custody.DatabaseEnablePending)); err != nil {
				t.Fatal(err)
			}
		})()
		if err := m.LoadUnattended(ctx); !errors.Is(err, ErrNeedsWindow) {
			t.Fatalf("LoadUnattended() = %v, want ErrNeedsWindow", err)
		}
		if mode, err := m.globalPrefs.DB().DatabaseMode(ctx, "b"); err != nil || mode != string(custody.DatabaseEnablePending) {
			t.Fatalf("database mode = %q, %v, want the change still pending", mode, err)
		}
	})
	t.Run("settings import", func(t *testing.T) {
		t.Parallel()
		m := reopenableAccounts(t, func(m *AccountManager) {
			if err := m.globalPrefs.DB().DeleteScope(ctx, "a"); err != nil {
				t.Fatal(err)
			}
		})()
		if err := m.LoadUnattended(ctx); !errors.Is(err, ErrNeedsWindow) {
			t.Fatalf("LoadUnattended() = %v, want ErrNeedsWindow", err)
		}
	})
}

func TestUnattendedHydratesRoomMetadataOnDemand(t *testing.T) {
	t.Parallel()
	// First sync seeds room state in SQLite; second sync sends only a timeline
	// event with no repeated room state, proving unattended mode skips full
	// initial DB hydration yet still resolves room and sender metadata from DB.
	const timelineOnlySync = `{
		"next_batch": "s3",
		"rooms": {"join": {"!band:example.org": {
			"timeline": {"events": [
				{"type": "m.room.message", "sender": "@bob:example.org", "event_id": "$second", "origin_server_ts": 3, "content": {"msgtype": "m.text", "body": "Bring cables"}}
			]}
		}}}
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if writeMinimalPostLoginStub(w, r) {
			return
		}
		if r.URL.Path != "/_matrix/client/v3/sync" {
			fmt.Fprint(w, "{}")
			return
		}
		q := r.URL.Query()
		switch {
		case q.Get("since") == "s1":
			fmt.Fprint(w, missedSync)
		case q.Get("since") == "s2":
			fmt.Fprint(w, timelineOnlySync)
		case q.Get("timeout") != "0":
			<-r.Context().Done()
		default:
			fmt.Fprintf(w, `{"next_batch": %q}`, q.Get("since"))
		}
	}))
	t.Cleanup(srv.Close)

	reopen := reopenableAccounts(t, func(m *AccountManager) {
		m.Session("b").Prefs.SetNotificationsEnabled(false)
		if err := m.Session("a").Service.client.DB.Account.Put(t.Context(), &database.Account{
			UserID: "@a:example.org", DeviceID: "DEV", AccessToken: "token", HomeserverURL: srv.URL, NextBatch: "s1", IsGuest: true,
		}); err != nil {
			t.Fatal(err)
		}
	})

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// Seed SQLite with room state via first sync.
	m1 := reopen()
	if err := m1.LoadUnattended(ctx); err != nil {
		t.Fatal(err)
	}
	m1.Start(ctx)
	if err := m1.CatchUp(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	m1.FlushAndStop()

	// Second unattended launch must not pre-hydrate st.Rooms on LoadUnattended,
	// yet must still populate RoomName and Sender when notifying.
	m2, shown, since := reopen(), &notificationList{}, time.Now()
	if err := m2.LoadUnattended(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	var preloadedRooms int
	m2.Session("a").Store.WithRLock(func(st *state.Store) { preloadedRooms = len(st.Rooms) })
	if preloadedRooms != 0 {
		t.Fatalf("unattended LoadUnattended preloaded %d rooms into UI state.Store, want 0", preloadedRooms)
	}
	m2.SetNotificationHandler(shown)
	m2.Start(ctx)
	if err := m2.CatchUpForPush(ctx, since, map[string][]PushTarget{
		"a": {{RoomID: "!band:example.org", EventID: "$second"}},
	}); err != nil {
		t.Fatal(err)
	}
	m2.FlushAndStop()

	if len(shown.got) != 1 || shown.got[0].RoomName != "Band" || shown.got[0].Latest().EventID != "$second" || shown.got[0].Latest().SenderName != "Bob" || shown.got[0].Latest().Preview.Text != "Bring cables" {
		t.Fatalf("notifications = %+v, want RoomName=Band, SenderName=Bob, Body=Bring cables", shown.got)
	}
}
