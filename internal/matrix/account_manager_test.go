// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"github.com/liustack/sqlite"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/connstate"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/hicli/database"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

func accountTestDirs(t *testing.T) config.Dirs {
	t.Helper()
	return config.Dirs{Config: t.TempDir(), Data: t.TempDir(), Cache: t.TempDir(), Logs: t.TempDir()}
}

func seedStoredAccount(t *testing.T, d config.Dirs, user id.UserID, keys *secretstoretest.Faulty) {
	t.Helper()
	if err := config.EnsureDirs(d); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(d, zerolog.Nop(), state.NewStore(), nil, func() {}, keys)
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	if err := svc.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	if user != "" {
		// Without cached cross-signing keys mautrix queries the homeserver during Load.
		if err := svc.client.CryptoStore.PutCrossSigningKey(t.Context(), user, id.XSUsageMaster, "test-master"); err != nil {
			t.Fatal(err)
		}
		if err := svc.client.DB.Account.Put(t.Context(), &database.Account{UserID: user, DeviceID: "DEV", HomeserverURL: "http://127.0.0.1:1", NextBatch: "s1"}); err != nil {
			t.Fatal(err)
		}
	}
}

func loadedAccounts(t *testing.T) (*AccountManager, *secretstoretest.Faulty) {
	t.Helper()
	d := accountTestDirs(t)
	keys := &secretstoretest.Faulty{}
	reg := config.AccountRegistry{ActiveAccountID: "a"}
	for _, key := range []string{"a", "b"} {
		dirs, err := config.AccountDirs(d, key)
		if err != nil {
			t.Fatal(err)
		}
		seedStoredAccount(t, dirs, id.UserID("@"+key+":example.org"), keys)
		reg.Accounts = append(reg.Accounts, config.AccountEntry{ID: key})
	}
	p := config.DefaultPreferences()
	p.MemoryCacheMB = 64
	p.MemoryCacheItems = 1024
	prefs := configtest.PrefsStore(t, d.Data, p)
	if err := config.SaveAccountRegistry(t.Context(), prefs.DB(), reg); err != nil {
		t.Fatal(err)
	}
	m := NewAccountManager(d, prefs, zerolog.Nop(), keys)
	t.Cleanup(m.FlushAndStop)
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	return m, keys
}

func savedAccounts(t *testing.T, m *AccountManager) config.AccountRegistry {
	t.Helper()
	reg, found, err := config.LoadAccountRegistry(t.Context(), m.globalPrefs.DB(), m.baseDirs.Config, nil)
	if err != nil || !found {
		t.Fatalf("registry found=%v: %v", found, err)
	}
	return reg
}

func TestAccountManagerMigratesSingleAccountAndLoadsLocal(t *testing.T) {
	t.Parallel()
	d := accountTestDirs(t)
	keys := &secretstoretest.Faulty{}
	seedStoredAccount(t, d, "@alice:example.org", keys)
	p := config.DefaultPreferences()
	p.PrivateReadReceipts = true
	p.MemoryCacheMB = 64
	configtest.WriteLegacyPreferences(t, d.Config, p)
	m := NewAccountManager(d, configtest.OpenPrefsStore(t, d), zerolog.Nop(), keys)
	defer m.FlushAndStop()
	if err := os.WriteFile(filepath.Join(d.Config, config.OverridesFile), []byte(`{"accounts":{"@alice:example.org":{"privacy.typing_notifications":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.SetOverrides(config.NewOverridesWatcher(d.Config))
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := m.ActiveSession()
	if s == nil || s.account().UserID != "@alice:example.org" {
		t.Fatal("legacy account not restored")
	}
	if !s.Prefs.Get().DisableTypingNotifications {
		t.Fatal("restored account missing its user override")
	}
	s.Service.client.MarkPresenceUnsupported()
	if _, err := os.Stat(filepath.Join(d.Data, "accounts", s.ID, "matrix.db")); err != nil {
		t.Fatal(err)
	}
	if !s.Prefs.Get().PrivateReadReceipts || !configtest.LoadAccountPreferences(t, d.Data, s.ID).PrivateReadReceipts || configtest.LoadPreferences(t, d.Data).MemoryCacheMB != 64 {
		t.Fatal("preferences not preserved")
	}
	if savedAccounts(t, m).Accounts[0].MigratePrefs {
		t.Fatal("migrate_prefs was not cleared")
	}
	if _, err := os.Stat(filepath.Join(d.Config, "preferences.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy device preferences.json was not deleted: %v", err)
	}
}

func TestAccountManagerResumesPendingPrefsMigration(t *testing.T) {
	t.Parallel()
	d := accountTestDirs(t)
	keys := &secretstoretest.Faulty{}
	const accID = "migrated"
	accDirs, err := config.AccountDirs(d, accID)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after MigrateSingleAccount saved the registry and before
	// openSession imported the account fields from legacy device preferences.json.
	seedStoredAccount(t, accDirs, "@alice:example.org", keys)
	p := config.DefaultPreferences()
	p.PrivateReadReceipts = true
	configtest.WriteLegacyPreferences(t, d.Config, p)
	prefs := configtest.OpenPrefsStore(t, d)
	if err := config.SaveAccountRegistry(t.Context(), prefs.DB(), config.AccountRegistry{
		ActiveAccountID: accID,
		Accounts:        []config.AccountEntry{{ID: accID, MigratePrefs: true}},
	}); err != nil {
		t.Fatal(err)
	}
	m := NewAccountManager(d, prefs, zerolog.Nop(), keys)
	defer m.FlushAndStop()
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := m.ActiveSession()
	if s == nil || !s.Prefs.Get().PrivateReadReceipts || !configtest.LoadAccountPreferences(t, d.Data, accID).PrivateReadReceipts {
		t.Fatal("pending account preferences were not imported")
	}
	if savedAccounts(t, m).Accounts[0].MigratePrefs {
		t.Fatal("migrate_prefs was not cleared after retry")
	}
	if _, err := os.Stat(filepath.Join(d.Config, "preferences.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy device preferences.json was not deleted after retry: %v", err)
	}
}

func TestAccountManagerPreflightBlocksBeforeUpgradingAnyAccount(t *testing.T) {
	t.Parallel()
	d := accountTestDirs(t)
	keys := &secretstoretest.Faulty{}
	dirsA, err := config.AccountDirs(d, "a")
	if err != nil {
		t.Fatal(err)
	}
	dirsB, err := config.AccountDirs(d, "b")
	if err != nil {
		t.Fatal(err)
	}
	// Account A has a valid v42 database; account B has a future matrix.db.
	seedStoredAccount(t, dirsA, "@a:example.org", keys)
	// Downgrade account A's version row to 42 to verify preflight stops before upgrading A to 43.
	dbA, err := sqlite.Open("file:" + filepath.ToSlash(filepath.Join(dirsA.Data, "matrix.db")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbA.ExecContext(t.Context(), "UPDATE version SET version = 42, compat = 10"); err != nil {
		_ = dbA.Close()
		t.Fatal(err)
	}
	if err := dbA.Close(); err != nil {
		t.Fatal(err)
	}
	if err := config.EnsureDirs(dirsB); err != nil {
		t.Fatal(err)
	}
	dbB, err := sqlite.Open("file:" + filepath.ToSlash(filepath.Join(dirsB.Data, "matrix.db")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbB.ExecContext(t.Context(), "CREATE TABLE version (version INTEGER, compat INTEGER); INSERT INTO version VALUES (999, 10);"); err != nil {
		_ = dbB.Close()
		t.Fatal(err)
	}
	if err := dbB.Close(); err != nil {
		t.Fatal(err)
	}
	prefs := configtest.PrefsStore(t, d.Data, config.DefaultPreferences())
	if err := config.SaveAccountRegistry(t.Context(), prefs.DB(), config.AccountRegistry{
		ActiveAccountID: "a",
		Accounts:        []config.AccountEntry{{ID: "a"}, {ID: "b"}},
	}); err != nil {
		t.Fatal(err)
	}
	m := NewAccountManager(d, prefs, zerolog.Nop(), keys)
	defer m.FlushAndStop()
	err = m.LoadLocal(t.Context())
	if !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("LoadLocal = %v, want ErrDatabaseDowngrade", err)
	}
	// Verify account A was not upgraded while account B was rejected.
	checkA, err := sqlite.Open("file:" + filepath.ToSlash(filepath.Join(dirsA.Data, "matrix.db")) + "?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = checkA.Close() }()
	var verA int
	if err := checkA.QueryRowContext(t.Context(), "SELECT version FROM version").Scan(&verA); err != nil {
		t.Fatal(err)
	}
	if verA != 42 {
		t.Fatalf("account A was upgraded to v%d despite account B failing preflight", verA)
	}
}

func TestAccountManagerDropsEmptyMigration(t *testing.T) {
	t.Parallel()
	d := accountTestDirs(t)
	keys := &secretstoretest.Faulty{}
	seedStoredAccount(t, d, "", keys)
	m := NewAccountManager(d, configtest.PrefsStore(t, d.Data, config.DefaultPreferences()), zerolog.Nop(), keys)
	defer m.FlushAndStop()
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.AccountCount() != 0 || len(savedAccounts(t, m).Accounts) != 0 || len(keys.Values) != 0 {
		t.Fatal("empty session retained")
	}
}

func TestAccountManagerLoadsMultipleAccountsAndSwitches(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	if m.AccountCount() != 2 || m.ActiveAccountID() != "a" || !m.HasUserID("@b:example.org") {
		t.Fatal("missing account")
	}
	check := func(key string, items int, b int64) {
		t.Helper()
		c := m.Session(key).Service.Media().MemoryStats()
		if c.MaxItems != items || c.MaxBytes != b {
			t.Fatalf("%s limits %d/%d", key, c.MaxItems, c.MaxBytes)
		}
	}
	check("a", 1024, 64<<20)
	check("b", 256, 16<<20)
	if _, err := m.SwitchAccount("missing"); !errors.Is(err, ErrAccountNotFound) {
		t.Fatal(err)
	}
	s, err := m.SwitchAccount("b")
	if err != nil || s != m.ActiveSession() || savedAccounts(t, m).ActiveAccountID != "b" {
		t.Fatalf("switch: %v", err)
	}
	check("b", 1024, 64<<20)
	check("a", 256, 16<<20)
	m.globalPrefs.Update(func(p *config.Preferences) { p.MemoryCacheMB = 32; p.MemoryCacheItems = 512 })
	check("b", 512, 32<<20)
	check("a", 256, 16<<20)
	s.Store.WithLock(func(st *state.Store) { st.Account.DisplayName = "Bob" })
	m.SyncRegistryMetadata()
	if savedAccounts(t, m).Accounts[1].DisplayName != "Bob" {
		t.Fatal("metadata stale")
	}
}

func checkAccountRemoved(t *testing.T, s *AccountSession) {
	t.Helper()
	for _, d := range []string{s.Dirs.Data, s.Dirs.Config, s.Dirs.Cache} {
		if _, err := os.Stat(d); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("directory retained: %s: %v", d, err)
		}
	}
}

func TestAccountManagerBeginCommitAndCancelPendingAccount(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	ctx := t.Context()
	begin := func() *AccountSession {
		t.Helper()
		s, err := m.BeginAddAccount(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := begin()
	if _, err := m.CommitPendingAccount(); !errors.Is(err, ErrPendingAccountNotReady) {
		t.Fatal(err)
	}
	if err := m.CancelPendingAccount(ctx); err != nil {
		t.Fatal(err)
	}
	checkAccountRemoved(t, s)
	if m.AccountCount() != 2 || m.ActiveAccountID() != "a" {
		t.Fatal("cancel changed registry")
	}
	login := func() *AccountSession {
		s := begin()
		s.Store.WithLock(func(st *state.Store) {
			st.Account = state.AccountState{LoggedIn: true, Verified: true, UserID: "@new:example.org"}
		})
		return s
	}
	s = login()
	if s.Service.notifications.recipient() != nil || len(savedAccounts(t, m).Accounts) != 2 {
		t.Fatal("pending account published")
	}
	committed, err := m.CommitPendingAccount()
	if err != nil || committed != s || m.ActiveSession() != s || m.PendingSession() != nil || savedAccounts(t, m).ActiveAccountID != s.ID {
		t.Fatalf("commit: %v", err)
	}
	dup := login()
	if _, err := m.CommitPendingAccount(); !errors.Is(err, ErrDuplicateAccount) || m.ActiveSession() != s || m.PendingSession() != dup || len(savedAccounts(t, m).Accounts) != 3 {
		t.Fatalf("duplicate: %v", err)
	}
}

func TestAccountManagerCanceledBeginKeepsNewPendingLogin(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	old, cancel := context.WithCancel(t.Context())
	cancel()
	current, err := m.BeginAddAccount(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	// The abandoned request reaches the manager after the user reopened Add Account.
	if late, err := m.BeginAddAccount(old); err == nil && late != current {
		t.Error("a canceled request opened another login")
	}
	if m.PendingSession() != current {
		t.Fatal("a canceled request displaced the new login")
	}
}

func TestAccountManagerLogoutRegistryFailureKeepsSession(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	active := m.ActiveSession()
	keyCount := len(keys.Values)
	if err := m.globalPrefs.DB().Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := m.LogoutAccount(t.Context(), "a"); err == nil {
		t.Fatal("logout succeeded with an unavailable registry")
	}
	if m.AccountCount() != 2 || m.ActiveSession() != active || len(keys.Values) != keyCount {
		t.Fatal("failed removal changed the active session or deleted account keys")
	}
	checkOpenAccount(t, m, "a")
}

func TestAccountManagerLogoutFallbackAndCleanup(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	a, b := m.Session("a"), m.Session("b")
	var switched bool
	m.SetOnActiveChanged(func(prev, next string) {
		if prev == "a" {
			switched = next == "b" && m.ActiveSession() == b && a.account().LoggedIn
		}
	})
	if next, err := m.LogoutAccount(t.Context(), "a"); err != nil || next != "b" || !switched || len(keys.Values) != 1 || !b.account().LoggedIn {
		t.Fatalf("logout: %q %v", next, err)
	}
	checkAccountRemoved(t, a)
	if next, err := m.LogoutAccount(t.Context(), "b"); err != nil || next != "" || m.ActiveAccountID() != "" || m.AccountCount() != 0 || len(keys.Values) != 0 || len(savedAccounts(t, m).Accounts) != 0 {
		t.Fatalf("last logout: %q %v", next, err)
	}
	checkAccountRemoved(t, b)
}

type accountNotificationRecorder struct {
	got       Notification
	dismissed string
	room      id.RoomID
}

func (r *accountNotificationRecorder) OnAccountNotification(n Notification) { r.got = n }
func (r *accountNotificationRecorder) OnAccountNotificationsDismissed(key string, room id.RoomID) {
	r.dismissed = key
	r.room = room
}

func TestAccountManagerNotificationRoutingAndTotalBadge(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	r := &accountNotificationRecorder{}
	m.SetNotificationHandler(r)
	for _, s := range m.Sessions() {
		s.Store.WithLock(func(st *state.Store) {
			st.Account.DisplayName = s.ID
			st.Rooms["!room"] = &state.Room{UnreadHighlights: 3, UnreadNotifs: 4, UnreadMessages: 5}
			st.Rooms["!muted"] = &state.Room{UnreadHighlights: 2}
		})
	}
	q := m.Session("b").Service.notifications
	q.show(Notification{RoomID: "!room"})
	q.dismiss("!room")
	if r.got.AccountID != "b" || r.got.AccountUserID != "@b:example.org" || r.got.AccountDisplayName != "b" || r.dismissed != "b" || r.room != "!room" {
		t.Fatalf("wrong routing: %+v", r)
	}
	if m.TotalBadgeCount() != 10 {
		t.Fatal("missing highlights")
	}
	m.Session("b").Prefs.SetRoomNotifyOverride("!muted", config.RoomNotifyOff)
	m.Session("a").Prefs.SetNotificationsEnabled(false)
	if m.TotalBadgeCount() != 3 {
		t.Fatalf("badge: %d", m.TotalBadgeCount())
	}
	v := m.Summaries()[1]
	if v.Active || v.UnreadHighlights != 5 || v.UnreadNotifs != 4 || v.UnreadMessages != 5 {
		t.Fatalf("summary: %+v", v)
	}
}

func TestAccountManagerReloginAfterStopDoesNotStart(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	b := m.Session("b")
	m.FlushAndStop()
	b.Service.finishRelogin(t.Context())
	b.started.Wait()
	if err := b.Service.Start(t.Context()); !errors.Is(err, ErrServiceStopped) {
		t.Fatalf("Start() after Stop = %v, want ErrServiceStopped", err)
	}
}

func TestAccountManagerSessionExpiredKeepsAccount(t *testing.T) {
	t.Parallel()
	m, _ := loadedAccounts(t)
	b := m.Session("b")
	done := make(chan bool, 1)
	m.SetOnSessionExpired(func(key string, user id.UserID) { done <- key == "b" && user == "@b:example.org" })
	// Simulate a sync caller that cannot finish until LogoutFunc returns.
	returned := make(chan error, 1)
	b.started.Go(func() { returned <- b.Service.client.LogoutFunc(t.Context()) })
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LogoutFunc waited on its caller")
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("callback got the wrong account")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("expiration deadlocked")
	}
	if m.Session("b") != b || m.AccountCount() != 2 {
		t.Fatal("the account was removed when its session ended")
	}
	if !b.Service.sessionEnded.Load() || !b.Service.client.IsLoggedIn() {
		t.Fatal("the ended session was not kept for signing in again")
	}
	if state, problem := b.Service.Conn().ConnState(); state != connstate.AccountError || problem != connstate.ProblemSessionEnded {
		t.Fatalf("ConnState() = %v, %v; want account error, session ended", state, problem)
	}
	// A second token error from another caller does not notify again.
	if err := b.Service.client.LogoutFunc(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
		t.Fatal("the same ended session was reported twice")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAccountManagerAppliesSettingsFileToAccounts(t *testing.T) {
	m, _ := loadedAccounts(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.OverridesFile), []byte(`{
		"privacy": {"private_read_receipts": true},
		"accounts": {"@b:example.org": {"presence.mode": "offline"}}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w := config.NewOverridesWatcher(dir)
	m.SetOverrides(w)
	byUser := map[id.UserID]*AccountSession{}
	for _, s := range m.Sessions() {
		byUser[s.account().UserID] = s
	}
	a, b := byUser["@a:example.org"], byUser["@b:example.org"]
	if a == nil || b == nil {
		t.Fatalf("sessions = %v", byUser)
	}
	if !a.Prefs.Get().PrivateReadReceipts || !b.Prefs.Get().PrivateReadReceipts {
		t.Fatal("a top-level account setting applies to every account")
	}
	if a.Prefs.Get().PresenceMode == config.PresenceOffline || b.Prefs.Get().PresenceMode != config.PresenceOffline {
		t.Fatal("an account's own section applies to that account only")
	}
	if err := os.WriteFile(filepath.Join(dir, config.OverridesFile), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Reload()
	if b.Prefs.Get().PresenceMode != config.PresenceAutomatic || b.Prefs.Source("presence.mode") != config.SourceDefault {
		t.Fatal("removing the override restores the account's own value")
	}
	m.FlushAndStop()
	if err := os.WriteFile(w.Path(), []byte(`{"privacy.private_read_receipts":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	w.Reload()
	if a.Prefs.Source("privacy.private_read_receipts") == config.SourceOverride {
		t.Fatal("stopped manager still receives overrides")
	}
}

func TestLockedAccountIsolation(t *testing.T) {
	for _, all := range []bool{false, true} {
		name := "partial"
		if all {
			name = "all"
		}
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			old, keys := loadedAccounts(t)
			a := old.Session("a")
			if err := a.Prefs.SetDatabaseMode(ctx, string(custody.DatabaseEnablePending)); err != nil {
				t.Fatal(err)
			}
			if all {
				if err := old.Session("b").Prefs.SetDatabaseMode(ctx, string(custody.DatabaseEnablePending)); err != nil {
					t.Fatal(err)
				}
			}
			old.FlushAndStop()
			// A crash after both swaps leaves the intent but not the final mode.
			databaseKeys, err := old.custody.PrepareDatabases(ctx, custody.Account{ID: a.ID, Dirs: a.Dirs})
			if err != nil {
				t.Fatal(err)
			}
			databaseKeys.Clear()
			if err := old.globalPrefs.DB().SetDatabaseMode(ctx, a.ID, string(custody.DatabaseEnablePending)); err != nil {
				t.Fatal(err)
			}
			key := accountPickleSecret(t, keys, a)
			saved := keys.Values[key]
			if saved == "" {
				t.Fatal("missing fixture key")
			}
			delete(keys.Values, key)
			if all {
				keys.ReadErr = errors.New("vault unavailable")
			}
			m := NewAccountManager(old.baseDirs, old.globalPrefs, zerolog.Nop(), keys)
			defer m.FlushAndStop()
			if err = m.LoadLocal(ctx); err != nil {
				t.Fatal(err)
			}
			if m.AccountCount() != 2 || m.Session("a") != nil || !m.Summaries()[0].Locked || !m.HasUserID("@a:example.org") {
				t.Fatal("locked account lost", m.Summaries())
			}
			if all {
				if m.ActiveSession() != nil || m.ActiveAccountID() != "" {
					t.Fatal("active locked account")
				}
			} else if m.ActiveAccountID() != "b" || len(m.Sessions()) != 1 {
				t.Fatal("no fallback")
			}
			if err = m.RetryUnlock(ctx, "a"); err == nil {
				t.Fatal("accepted unavailable key")
			}
			m.SyncRegistryMetadata()
			reg := savedAccounts(t, m)
			if len(reg.Accounts) != 2 || reg.Accounts[0].UserID != "@a:example.org" || m.Summaries()[0].Unlocking {
				t.Fatal("failed retry changed registry or stayed busy")
			}
			keys.ReadErr = nil
			keys.Values[key] = saved
			if err = m.RetryUnlock(ctx, "a"); err != nil {
				t.Fatal(err)
			}
			if m.Session("a") == nil || m.Summaries()[0].Locked {
				t.Fatal("account still locked")
			}
			if all {
				if m.ActiveAccountID() != "a" {
					t.Fatal("first unlocked account not activated")
				}
				if next, err := m.LogoutAccount(ctx, "a"); err != nil || next != "" || m.AccountCount() != 1 || !m.Summaries()[0].Locked {
					t.Fatal("lost last locked account", err)
				}
				if err = m.RetryUnlock(ctx, "b"); err != nil || m.ActiveAccountID() != "b" {
					t.Fatal("retry after logout", err)
				}
			} else if m.ActiveAccountID() != "b" {
				t.Fatal("retry switched workspace")
			}
		})
	}
}

func quietAccountPresence(m *AccountManager) {
	for _, s := range m.Sessions() {
		s.Service.client.MarkPresenceUnsupported()
	}
}

func reloadAccounts(t *testing.T, old *AccountManager, keys *secretstoretest.Faulty) *AccountManager {
	t.Helper()
	old.FlushAndStop()
	m := NewAccountManager(old.baseDirs, old.globalPrefs, zerolog.Nop(), keys)
	t.Cleanup(m.FlushAndStop)
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	return m
}

func checkAccountEncryption(t *testing.T, s *AccountSession, enabled bool) {
	t.Helper()
	want := custody.DatabasePlain
	if enabled {
		want = custody.DatabaseEncrypted
	}
	if mode, err := s.Service.DatabaseMode(); err != nil || mode != want {
		t.Fatalf("%s mode = %q, %v; want %q", s.ID, mode, err, want)
	}
	for _, path := range []string{filepath.Join(s.Dirs.Data, "matrix.db"), filepath.Join(s.Dirs.Cache, "cache.db")} {
		if got, err := custody.EncryptedHeader(path); err != nil || got != enabled {
			t.Fatalf("encryptedHeader(%s) = %v, %v; want %v", path, got, err, enabled)
		}
	}
}

func checkOpenAccount(t *testing.T, m *AccountManager, key string) {
	t.Helper()
	s := m.Session(key)
	if s == nil || !s.account().LoggedIn {
		t.Fatalf("account %s not logged in", key)
	}
	user, err := s.Service.client.DB.Account.GetFirstUserID(t.Context())
	if err != nil || user != id.UserID("@"+key+":example.org") {
		t.Fatalf("account %s: stored user = %q, %v", key, user, err)
	}
}

func TestAccountManagerSetDatabaseEncryptionRoundTrip(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	for _, enabled := range []bool{true, false} {
		check := func() {
			t.Helper()
			if m.DatabaseEncryptionEnabled() != enabled || m.IsMigrating() || m.ActiveAccountID() != "a" {
				t.Fatalf("after setting encryption to %v: enabled=%v migrating=%v active=%q", enabled, m.DatabaseEncryptionEnabled(), m.IsMigrating(), m.ActiveAccountID())
			}
			for _, key := range []string{"a", "b"} {
				checkOpenAccount(t, m, key)
				checkAccountEncryption(t, m.Session(key), enabled)
			}
		}
		reloads := 0
		m.SetOnSessionsReloaded(func() { reloads++; quietAccountPresence(m) })
		if err := m.SetDatabaseEncryption(t.Context(), enabled); err != nil {
			t.Fatal(err)
		}
		if reloads != 1 {
			t.Fatalf("reloads = %d, want 1", reloads)
		}
		check()
		m = reloadAccounts(t, m, keys)
		check()
	}
}

func TestAccountManagerSetDatabaseEncryptionPreflightFailure(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	a, b := m.ActiveSession(), m.Session("b")
	keys.ReadErr = core.ErrSecretsUnavailable
	if err := m.SetDatabaseEncryption(t.Context(), true); !errors.Is(err, custody.ErrDatabaseEncryptionUnavailable) {
		t.Fatalf("preflight: %v", err)
	}
	if m.ActiveSession() != a || m.Session("b") != b || m.DatabaseEncryptionEnabled() || m.IsMigrating() {
		t.Fatal("preflight failure changed sessions or encryption state")
	}
	for _, s := range []*AccountSession{a, b} {
		checkOpenAccount(t, m, s.ID)
		checkAccountEncryption(t, s, false)
	}
}

func accountPickleSecret(t *testing.T, keys *secretstoretest.Faulty, s *AccountSession) string {
	t.Helper()
	profile, err := os.ReadFile(filepath.Join(s.Dirs.Data, "secrets.id"))
	if err != nil {
		t.Fatal(err)
	}
	for name := range keys.Values {
		if strings.HasPrefix(name, string(profile)+"/") {
			return name
		}
	}
	t.Fatalf("no secret stored for account %s", s.ID)
	return ""
}

func TestAccountManagerSetDatabaseEncryptionRefusesLockedAccounts(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	if err := m.SetDatabaseEncryption(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	delete(keys.Values, accountPickleSecret(t, keys, m.Session("b")))
	quietAccountPresence(m)
	m = reloadAccounts(t, m, keys)
	if !m.HasLockedAccounts() || m.Session("b") != nil {
		t.Fatal("b not locked")
	}
	if err := m.SetDatabaseEncryption(t.Context(), false); !errors.Is(err, ErrLockedAccountsPresent) {
		t.Fatalf("disable with locked account: %v", err)
	}
	checkOpenAccount(t, m, "a")
	if !m.DatabaseEncryptionEnabled() || m.IsMigrating() {
		t.Fatal("refused migration changed encryption state")
	}
}

func TestAccountManagerNewAccountInheritsEncryption(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	if err := m.SetDatabaseEncryption(ctx, true); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	s, err := m.BeginAddAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	checkAccountEncryption(t, s, true)
	if err := m.CancelPendingAccount(ctx); err != nil {
		t.Fatal(err)
	}
	keys.WriteErr = core.ErrSecretsUnavailable
	if s, err := m.BeginAddAccount(ctx); !errors.Is(err, custody.ErrDatabaseEncryptionUnavailable) || s != nil || m.PendingSession() != nil {
		t.Fatalf("add without secure storage: %v", err)
	}
	if files, err := filepath.Glob(filepath.Join(m.baseDirs.Data, "accounts", "*", "pickle.key")); err != nil || len(files) != 0 {
		t.Fatalf("plaintext keys: %v, %v", files, err)
	}
}

func TestAccountManagerRetryUnlockAllAndRemoveLockedAccount(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	if err := m.SetDatabaseEncryption(ctx, true); err != nil {
		t.Fatal(err)
	}
	a, b := m.Session("a"), m.Session("b")
	if err := m.RemoveLockedAccount(ctx, "a"); err == nil || m.Session("a") != a {
		t.Fatal("accepted removal of open account")
	}
	ka, kb := accountPickleSecret(t, keys, a), accountPickleSecret(t, keys, b)
	if keys.Values[ka] == "" || keys.Values[kb] == "" {
		t.Fatal("missing fixture keys")
	}
	keys.ReadErr = core.ErrSecretsUnavailable
	quietAccountPresence(m)
	m = reloadAccounts(t, m, keys)
	if len(m.Sessions()) != 0 || m.AccountCount() != 2 {
		t.Fatal("expected two locked accounts")
	}
	if err := m.RemoveLockedAccount(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	checkAccountRemoved(t, a)
	reg := savedAccounts(t, m)
	if len(reg.Accounts) != 1 || reg.Accounts[0].ID != "b" || !m.HasLockedAccounts() || m.AccountCount() != 1 {
		t.Fatal("expected only locked b after removal")
	}
	if _, ok := keys.Values[ka]; ok || keys.Values[kb] == "" {
		t.Fatal("wrong secure keys after removal")
	}
	if mode, err := m.globalPrefs.DB().DatabaseMode(ctx, "a"); err != nil || mode != "plain" {
		t.Fatalf("removed account mode: %q, %v", mode, err)
	}
	keys.ReadErr = nil
	if err := m.RetryUnlockAll(ctx); err != nil {
		t.Fatal(err)
	}
	if m.HasLockedAccounts() || m.ActiveAccountID() != "b" || len(m.Sessions()) != 1 {
		t.Fatal("remaining account not activated")
	}
	quietAccountPresence(m)
	checkOpenAccount(t, m, "b")
	checkAccountEncryption(t, m.Session("b"), true)
}
