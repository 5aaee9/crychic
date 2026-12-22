// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/custody"
	"crychic/internal/hicli/database"
	"crychic/internal/instance"
	"crychic/internal/keywrap"
	"crychic/internal/matrix/uia"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

// hookedSecrets runs a hook before each write or delete reaches the store.
type hookedSecrets struct {
	*secretstoretest.Faulty
	beforeSet    func() error
	beforeDelete func()
	deleteErr    error
}

func (s *hookedSecrets) Set(name, value string) error {
	if s.beforeSet != nil {
		if err := s.beforeSet(); err != nil {
			return err
		}
	}
	return s.Faulty.Set(name, value)
}

func (s *hookedSecrets) Delete(name string) error {
	if s.beforeDelete != nil {
		s.beforeDelete()
	}
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.Faulty.Delete(name)
}

func unlockAccounts(t *testing.T, m *AccountManager, passphrase string) {
	t.Helper()
	if !m.PassphraseEnabled() || m.PassphraseUnlocked() || len(m.Sessions()) != 0 {
		t.Fatalf("before unlock: enabled=%v unlocked=%v sessions=%d", m.PassphraseEnabled(), m.PassphraseUnlocked(), len(m.Sessions()))
	}
	if err := m.UnlockPassphrase(t.Context(), passphrase); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, m, id)
	}
}

func TestPassphraseVaultFinishesInterruptedMigration(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	a := m.Session("a")
	if err := a.Cache.PutMedia(ctx, "marker", "image/png", []byte("preserved")); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(a.Dirs.Cache, "cache.db")
	for _, enabled := range []bool{true, false} {
		m.FlushAndStop()
		unconverted, err := os.ReadFile(cachePath)
		if err != nil {
			t.Fatal(err)
		}
		m = reloadAccountsWithKDF(t, m, keys)
		unlockAccounts(t, m, "vault-pass")
		if err := m.SetDatabaseEncryption(ctx, enabled); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		m.FlushAndStop()

		// Imitate a crash after only matrix.db was swapped.
		if err := os.WriteFile(cachePath, unconverted, 0o600); err != nil {
			t.Fatal(err)
		}
		pending := custody.DatabaseDisablePending
		if enabled {
			pending = custody.DatabaseEnablePending
		}
		if err := m.globalPrefs.DB().SetDatabaseMode(ctx, "a", string(pending)); err != nil {
			t.Fatal(err)
		}

		m = reloadAccountsWithKDF(t, m, keys)
		unlockAccounts(t, m, "vault-pass")
		for _, id := range []string{"a", "b"} {
			checkAccountEncryption(t, m.Session(id), enabled)
		}
		data, _, ok, err := m.Session("a").Cache.GetMedia(ctx, "marker")
		if err != nil || !ok || string(data) != "preserved" {
			t.Fatalf("enabled=%v: cached media = %q, %v, %v", enabled, data, ok, err)
		}
	}
}

func TestEnablePassphraseKeepsSystemKeysWhenVerificationFails(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	a, b := m.Session("a"), m.Session("b")
	saved := maps.Clone(keys.Values)
	editSettingsDB(t, m, `CREATE TRIGGER corrupt_wrap AFTER INSERT ON account_key_wrap WHEN NEW.scope = 'b'
		BEGIN UPDATE account_key_wrap SET wrapped_key = zeroblob(60) WHERE scope = 'b'; END`)

	if err := m.EnablePassphrase(ctx, "vault-pass"); !errors.Is(err, keywrap.ErrUnwrapFailed) {
		t.Fatalf("EnablePassphrase with a corrupt wrap = %v, want ErrUnwrapFailed", err)
	}
	if !maps.Equal(keys.Values, saved) {
		t.Fatal("failed verification changed the system keys")
	}
	if m.Session("a") != a || m.Session("b") != b || m.IsMigrating() {
		t.Fatal("failed verification replaced sessions")
	}
	if a.Service.stopped.Load() || b.Service.stopped.Load() {
		t.Fatal("failed verification stopped sessions")
	}
	if wraps, err := m.globalPrefs.DB().AccountKeyWraps(ctx); m.PassphraseEnabled() || err != nil || len(wraps) != 0 {
		t.Fatalf("failed verification kept the vault: enabled=%v wraps=%d err=%v", m.PassphraseEnabled(), len(wraps), err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, m, id)
	}
}

func TestEnablePassphraseDeletesSystemKeysAfterSessionsStop(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	m = reloadAccountsWithKDF(t, m, hooked)
	sessions := m.Sessions()
	deletes := 0
	hooked.beforeDelete = func() {
		deletes++
		for _, s := range sessions {
			if !s.Service.stopped.Load() {
				t.Errorf("system key deleted while account %s was open", s.ID)
			}
		}
	}
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if deletes != 2 {
		t.Fatalf("deletes = %d, want 2", deletes)
	}
}

func TestPassphraseVaultOpensAfterInterruptedEnable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	m = reloadAccountsWithKDF(t, m, hooked)

	type image struct {
		dirs config.Dirs
		keys *secretstoretest.Faulty
	}
	// Each image is what a crash just before that delete leaves behind.
	var images []image
	hooked.beforeDelete = func() {
		img := image{accountTestDirs(t), &secretstoretest.Faulty{Values: maps.Clone(keys.Values)}}
		for _, dir := range [][2]string{{m.baseDirs.Config, img.dirs.Config}, {m.baseDirs.Data, img.dirs.Data}, {m.baseDirs.Cache, img.dirs.Cache}} {
			if err := os.CopyFS(dir[1], os.DirFS(dir[0])); err != nil {
				t.Fatal(err)
			}
		}
		images = append(images, img)
	}
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if len(images) != 2 {
		t.Fatalf("images = %d, want 2", len(images))
	}
	for _, img := range images {
		next := NewAccountManager(img.dirs, configtest.OpenPrefsStore(t, img.dirs), zerolog.Nop(), img.keys)
		next.custody.KDFParams = fastKDFParams
		t.Cleanup(next.FlushAndStop)
		if err := next.LoadLocal(ctx); err != nil {
			t.Fatal(err)
		}
		unlockAccounts(t, next, "vault-pass")
	}
}

func TestDisablePassphraseRollsBackWrittenKeys(t *testing.T) {
	t.Parallel()
	enabledVault := func(t *testing.T) (*AccountManager, *hookedSecrets) {
		t.Helper()
		m, keys := loadedAccounts(t)
		hooked := &hookedSecrets{Faulty: keys}
		m = reloadAccountsWithKDF(t, m, hooked)
		if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		return m, hooked
	}
	check := func(t *testing.T, m *AccountManager, keys *hookedSecrets) {
		t.Helper()
		if len(keys.Values) != 0 {
			t.Fatalf("failed disable left %d system keys", len(keys.Values))
		}
		if !m.PassphraseEnabled() || !m.PassphraseUnlocked() || m.IsMigrating() {
			t.Fatalf("failed disable: enabled=%v unlocked=%v migrating=%v", m.PassphraseEnabled(), m.PassphraseUnlocked(), m.IsMigrating())
		}
		for _, id := range []string{"a", "b"} {
			checkOpenAccount(t, m, id)
		}
		unlockAccounts(t, reloadAccountsWithKDF(t, m, keys), "vault-pass")
	}

	t.Run("second-write", func(t *testing.T) {
		t.Parallel()
		m, keys := enabledVault(t)
		a, b := m.Session("a"), m.Session("b")
		refused := errors.New("refused")
		writes := 0
		keys.beforeSet = func() error {
			if writes++; writes == 2 {
				return refused
			}
			return nil
		}
		if err := m.DisablePassphrase(t.Context(), "vault-pass"); !errors.Is(err, refused) {
			t.Fatalf("DisablePassphrase = %v, want the write error", err)
		}
		if m.Session("a") != a || m.Session("b") != b {
			t.Fatal("failed write replaced sessions")
		}
		check(t, m, keys)
	})

	t.Run("vault-delete", func(t *testing.T) {
		t.Parallel()
		m, keys := enabledVault(t)
		editSettingsDB(t, m, `CREATE TRIGGER keep_vault BEFORE DELETE ON passphrase_vault
			BEGIN SELECT RAISE(ABORT, 'vault delete refused'); END`)
		writes := 0
		keys.beforeSet = func() error { writes++; return nil }
		if err := m.DisablePassphrase(t.Context(), "vault-pass"); err == nil {
			t.Fatal("DisablePassphrase ignored the failed vault delete")
		}
		quietAccountPresence(m)
		if writes != 2 {
			t.Fatalf("system keys written before the vault delete = %d, want 2", writes)
		}
		check(t, m, keys)
	})
}

func TestDisablePassphraseCanceledBeforeSessionsStop(t *testing.T) {
	t.Parallel()
	m, faulty := loadedAccounts(t)
	keys := &hookedSecrets{Faulty: faulty}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	a, b := m.Session("a"), m.Session("b")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	writes := 0
	keys.beforeSet = func() error {
		if writes++; writes == 2 {
			cancel()
		}
		return nil
	}
	if err := m.DisablePassphrase(ctx, "vault-pass"); !errors.Is(err, context.Canceled) {
		t.Fatalf("DisablePassphrase = %v, want context.Canceled", err)
	}
	if writes != 2 || len(keys.Values) != 0 {
		t.Fatalf("writes = %d, keys left = %d", writes, len(keys.Values))
	}
	if m.Session("a") != a || m.Session("b") != b || a.Service.stopped.Load() || b.Service.stopped.Load() || m.IsMigrating() {
		t.Fatal("canceled disable touched the sessions")
	}
	if !m.PassphraseEnabled() || !m.PassphraseUnlocked() {
		t.Fatal("canceled disable dropped the vault")
	}
}

// canceledAtDetach is a context that ends when detachSessions checks it, which
// is the only check made while the manager is locked.
type canceledAtDetach struct {
	context.Context
	m *AccountManager
}

func (c canceledAtDetach) Err() error {
	if !c.m.mu.TryRLock() {
		return context.Canceled
	}
	c.m.mu.RUnlock()
	return c.Context.Err()
}

func TestEncryptionChangesCanceledBeforeSessionsStop(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		change func(*AccountManager, context.Context) error
	}{
		{"passphrase", func(m *AccountManager, ctx context.Context) error {
			return m.EnablePassphrase(ctx, "vault-pass")
		}},
		{"databases", func(m *AccountManager, ctx context.Context) error {
			return m.SetDatabaseEncryption(ctx, true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, keys := loadedAccounts(t)
			m.custody.KDFParams = fastKDFParams
			a, b, saved := m.Session("a"), m.Session("b"), maps.Clone(keys.Values)
			if err := tc.change(m, canceledAtDetach{t.Context(), m}); !errors.Is(err, context.Canceled) {
				t.Fatalf("change = %v, want context.Canceled", err)
			}
			if m.Session("a") != a || m.Session("b") != b || a.Service.stopped.Load() || b.Service.stopped.Load() || m.IsMigrating() {
				t.Fatal("canceled change touched the sessions")
			}
			if m.PassphraseEnabled() || m.DatabaseEncryptionEnabled() || !maps.Equal(keys.Values, saved) {
				t.Fatal("canceled change kept its writes")
			}
			for _, s := range []*AccountSession{a, b} {
				checkAccountEncryption(t, s, false)
			}
		})
	}
}

func TestVaultKeyNotInstalledAfterStop(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	m = reloadAccountsWithKDF(t, m, keys)
	unlock, err := m.custody.PrepareUnlock(t.Context(), "vault-pass", m.lockedAccounts())
	if err != nil {
		t.Fatal(err)
	}
	m.FlushAndStop()
	if m.installUnlock(unlock) || m.PassphraseUnlocked() {
		t.Fatal("vault key installed after the manager stopped")
	}
}

func TestSetDatabaseEncryptionPartialFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		broken    string
		encrypted map[string]bool
	}{
		{"a", map[string]bool{"a": false, "b": false}},
		{"b", map[string]bool{"a": true, "b": false}},
	} {
		t.Run(tc.broken, func(t *testing.T) {
			t.Parallel()
			m, keys := loadedAccounts(t)
			lock, err := instance.Acquire(filepath.Join(m.Session(tc.broken).Dirs.Data, ".db-migration"))
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Close()
			if err := m.SetDatabaseEncryption(t.Context(), true); !errors.Is(err, instance.ErrAlreadyRunning) {
				t.Fatalf("SetDatabaseEncryption = %v, want ErrAlreadyRunning", err)
			}
			quietAccountPresence(m)
			check := func() {
				t.Helper()
				if m.DatabaseEncryptionEnabled() || m.IsMigrating() || m.HasLockedAccounts() {
					t.Fatalf("enabled=%v migrating=%v locked=%v", m.DatabaseEncryptionEnabled(), m.IsMigrating(), m.HasLockedAccounts())
				}
				for id, encrypted := range tc.encrypted {
					checkOpenAccount(t, m, id)
					checkAccountEncryption(t, m.Session(id), encrypted)
				}
			}
			check()
			m = reloadAccounts(t, m, keys)
			check()
		})
	}
}

func TestPassphraseVaultUnlockIsolatesBrokenAccount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, edit string
		want       error
	}{
		{"corrupt", "UPDATE account_key_wrap SET wrapped_key = zeroblob(60) WHERE scope = 'a'", keywrap.ErrUnwrapFailed},
		{"missing", "DELETE FROM account_key_wrap WHERE scope = 'a'", custody.ErrPassphraseKeyMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			m, keys := loadedAccounts(t)
			m.custody.KDFParams = fastKDFParams
			if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
				t.Fatal(err)
			}
			m.FlushAndStop()
			editSettingsDB(t, m, tc.edit)
			m = reloadAccountsWithKDF(t, m, keys)
			if err := m.UnlockPassphrase(ctx, "vault-pass"); !errors.Is(err, tc.want) {
				t.Fatalf("UnlockPassphrase = %v, want %v", err, tc.want)
			}
			quietAccountPresence(m)
			checkOpenAccount(t, m, "b")
			if !m.PassphraseUnlocked() || m.Session("a") != nil || !m.Summaries()[0].Locked || m.AccountCount() != 2 || m.ActiveAccountID() != "b" {
				t.Fatalf("unlocked=%v summaries=%+v active=%q", m.PassphraseUnlocked(), m.Summaries(), m.ActiveAccountID())
			}
		})
	}
}

// crashImage is what a crash at one moment leaves on disk and in secure storage.
type crashImage struct {
	dirs config.Dirs
	keys *secretstoretest.Faulty
}

func takeCrashImage(t *testing.T, m *AccountManager, keys *secretstoretest.Faulty) crashImage {
	t.Helper()
	img := crashImage{accountTestDirs(t), &secretstoretest.Faulty{Values: maps.Clone(keys.Values)}}
	for _, dir := range [][2]string{{m.baseDirs.Config, img.dirs.Config}, {m.baseDirs.Data, img.dirs.Data}, {m.baseDirs.Cache, img.dirs.Cache}} {
		if err := os.CopyFS(dir[1], os.DirFS(dir[0])); err != nil {
			t.Fatal(err)
		}
	}
	return img
}

func (img crashImage) launch(t *testing.T) *AccountManager {
	t.Helper()
	m := NewAccountManager(img.dirs, configtest.OpenPrefsStore(t, img.dirs), zerolog.Nop(), img.keys)
	m.custody.KDFParams = fastKDFParams
	t.Cleanup(m.FlushAndStop)
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	return m
}

func vaultAccounts(t *testing.T) (*AccountManager, *secretstoretest.Faulty) {
	t.Helper()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	return m, keys
}

func checkNoVault(t *testing.T, m *AccountManager) {
	t.Helper()
	wraps, err := m.globalPrefs.DB().AccountKeyWraps(t.Context())
	if err != nil || len(wraps) != 0 || m.PassphraseEnabled() || m.PassphraseUnlocked() || m.custody.VaultActive() {
		t.Fatalf("vault left: wraps=%d enabled=%v unlocked=%v active=%v err=%v", len(wraps), m.PassphraseEnabled(), m.PassphraseUnlocked(), m.custody.VaultActive(), err)
	}
}

func TestLogoutOfLastAccountEndsPassphrase(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := vaultAccounts(t)
	if _, err := m.LogoutAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if !m.PassphraseEnabled() || !m.PassphraseUnlocked() {
		t.Fatal("logging out one of two accounts ended the passphrase")
	}
	pending, err := m.BeginAddAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pending.Service.client.MarkPresenceUnsupported()
	// The registry is saved here, and the account's files are still there.
	var crashed crashImage
	m.SetOnActiveChanged(func(string, string) { crashed = takeCrashImage(t, m, keys) })
	if _, err := m.LogoutAccount(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	checkNoVault(t, m)
	if m.PendingSession() != nil {
		t.Fatal("a pending account outlived the vault that held its key")
	}
	checkAccountRemoved(t, pending)
	if _, err := m.BeginAddAccount(ctx); err != nil {
		t.Fatal(err)
	}
	if len(keys.Values) != 1 {
		t.Fatalf("system keys after the vault ended = %d, want 1", len(keys.Values))
	}
	for _, next := range []*AccountManager{crashed.launch(t), reloadAccountsWithKDF(t, m, keys)} {
		checkNoVault(t, next)
		if next.AccountCount() != 0 {
			t.Fatalf("accounts = %d", next.AccountCount())
		}
	}
}

func TestRemoveLastBrokenAccountEndsUnlockedPassphrase(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := vaultAccounts(t)
	if _, err := m.LogoutAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	m.FlushAndStop()
	editSettingsDB(t, m, "UPDATE account_key_wrap SET wrapped_key = zeroblob(60)")
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.UnlockPassphrase(ctx, "vault-pass"); !errors.Is(err, keywrap.ErrUnwrapFailed) || !m.PassphraseUnlocked() {
		t.Fatalf("UnlockPassphrase = %v, unlocked=%v", err, m.PassphraseUnlocked())
	}
	if err := m.RemoveLockedAccount(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	checkNoVault(t, m)
	checkNoVault(t, reloadAccountsWithKDF(t, m, keys))
}

func TestLoadLocalClearsVaultLeftByLastLogout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, left string
		ok         bool
	}{
		{"no-files", "", true},
		{"matrix-db", "matrix.db", false},
		{"cache-db", "cache.db", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, keys := vaultAccounts(t)
			m.FlushAndStop()
			editSettingsDB(t, m, "DELETE FROM account_registry")
			for _, id := range []string{"a", "b"} {
				if err := config.CleanupAccountDirs(m.baseDirs, id); err != nil {
					t.Fatal(err)
				}
			}
			if tc.left != "" {
				root := m.baseDirs.Data
				if tc.left == "cache.db" {
					root = m.baseDirs.Cache
				}
				dir := filepath.Join(root, "accounts", "a")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, tc.left), []byte("data"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			next := NewAccountManager(m.baseDirs, m.globalPrefs, zerolog.Nop(), keys)
			t.Cleanup(next.FlushAndStop)
			if err := next.LoadLocal(t.Context()); (err == nil) != tc.ok {
				t.Fatalf("LoadLocal = %v, want success %v", err, tc.ok)
			}
			if tc.ok {
				checkNoVault(t, next)
			} else if !next.PassphraseEnabled() {
				t.Fatal("vault cleared while a database is left")
			}
		})
	}
}

func TestLogoutKeepsKeyInVault(t *testing.T) {
	t.Parallel()
	for _, encrypted := range []bool{false, true} {
		for _, pending := range []bool{false, true} {
			t.Run(fmt.Sprintf("encrypted=%v/pending=%v", encrypted, pending), func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()
				m, keys := vaultAccounts(t)
				if encrypted {
					if err := m.SetDatabaseEncryption(ctx, true); err != nil {
						t.Fatal(err)
					}
					quietAccountPresence(m)
				}
				s := m.Session("a")
				user := id.UserID("@a:example.org")
				if pending {
					var err error
					if s, err = m.BeginAddAccount(ctx); err != nil {
						t.Fatal(err)
					}
					user = "@new:example.org"
				}
				if err := s.Service.Logout(ctx); err != nil {
					t.Fatal(err)
				}
				if len(keys.Values) != 0 {
					t.Fatalf("logout wrote %d keys to the system store", len(keys.Values))
				}
				if _, err := os.Stat(filepath.Join(s.Dirs.Data, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("logout wrote a key file: %v", err)
				}
				if got := s.Service.LocalCredentialProtection(); got != custody.LocalCredentialProtectionPassphrase {
					t.Fatalf("protection after logout = %v, want passphrase", got)
				}
				checkAccountEncryption(t, s, encrypted)

				// Sign in again on the new database: the vault must open it later.
				if err := s.Service.client.CryptoStore.PutCrossSigningKey(ctx, user, id.XSUsageMaster, "test-master"); err != nil {
					t.Fatal(err)
				}
				if err := s.Service.client.DB.Account.Put(ctx, &database.Account{UserID: user, DeviceID: "DEV", AccessToken: "token", HomeserverURL: "http://127.0.0.1:1", NextBatch: "s1"}); err != nil {
					t.Fatal(err)
				}
				s.Store.WithLock(func(st *state.Store) {
					st.Account = state.AccountState{LoggedIn: true, Verified: true, UserID: user}
				})
				if pending {
					if _, err := m.CommitPendingAccount(); err != nil {
						t.Fatal(err)
					}
				}
				m = reloadAccountsWithKDF(t, m, keys)
				if err := m.UnlockPassphrase(ctx, "vault-pass"); err != nil {
					t.Fatal(err)
				}
				quietAccountPresence(m)
				if got := m.Session(s.ID); got == nil || got.account().UserID != user {
					t.Fatal("the vault does not open the new database")
				}
			})
		}
	}
}

func TestLogoutFailsBeforeDeletingWithoutVaultKey(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		logout func(*Service, context.Context) error
	}{
		{"logout", (*Service).Logout},
		{"logout-all", (*Service).LogoutAll},
		{"deactivate", func(s *Service, ctx context.Context) error {
			return s.DeactivateAccount(ctx, false, &uia.Auth{Session: "S", Password: "right"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, keys := vaultAccounts(t)
			var requests atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				_, _ = w.Write([]byte("{}"))
			}))
			t.Cleanup(srv.Close)
			u, err := url.Parse(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			s := m.Session("a")
			s.Service.client.Client.HomeserverURL = u
			m.custody.Close()
			if err := tc.logout(s.Service, t.Context()); !errors.Is(err, custody.ErrPassphraseVaultLocked) {
				t.Fatalf("logout without the vault key = %v, want ErrPassphraseVaultLocked", err)
			}
			if n := requests.Load(); n != 0 || len(keys.Values) != 0 {
				t.Fatalf("requests = %d, system keys = %d", n, len(keys.Values))
			}
			checkOpenAccount(t, m, "a")
		})
	}
}

func hasSecretsID(t *testing.T, m *AccountManager, account string) bool {
	t.Helper()
	dirs, err := config.AccountDirs(m.baseDirs, account)
	if err != nil {
		t.Fatal(err)
	}
	return custody.SecretProfileID(dirs.Data) != ""
}

func checkNoSystemKeys(t *testing.T, m *AccountManager, keys *secretstoretest.Faulty) {
	t.Helper()
	if len(keys.Values) != 0 || hasSecretsID(t, m, "a") || hasSecretsID(t, m, "b") {
		t.Fatalf("system copies left: keys=%d a=%v b=%v", len(keys.Values), hasSecretsID(t, m, "a"), hasSecretsID(t, m, "b"))
	}
}

func TestUnlockDeletesKeysLeftByInterruptedEnable(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	m = reloadAccountsWithKDF(t, m, hooked)
	var images []crashImage
	hooked.beforeDelete = func() { images = append(images, takeCrashImage(t, m, keys)) }
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if len(images) != 2 {
		t.Fatalf("images = %d, want 2", len(images))
	}
	for i, img := range images {
		next := img.launch(t)
		if len(img.keys.Values) != 2-i {
			t.Fatalf("image %d has %d system keys", i, len(img.keys.Values))
		}
		unlockAccounts(t, next, "vault-pass")
		checkNoSystemKeys(t, next, img.keys)
	}
}

func TestUnlockDeletesKeysLeftByInterruptedDisable(t *testing.T) {
	t.Parallel()
	m, keys := vaultAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	m = reloadAccountsWithKDF(t, m, hooked)
	unlockAccounts(t, m, "vault-pass")
	var images []crashImage
	hooked.beforeSet = func() error { images = append(images, takeCrashImage(t, m, keys)); return nil }
	change, err := m.custody.PrepareDisable(t.Context(), "vault-pass", closedAccounts(m.Sessions()))
	if err != nil {
		t.Fatal(err)
	}
	images = append(images, takeCrashImage(t, m, keys))
	change.Rollback()
	if len(images) != 3 {
		t.Fatalf("images = %d, want 3", len(images))
	}
	for i, img := range images {
		if len(img.keys.Values) != i {
			t.Fatalf("image %d has %d system keys", i, len(img.keys.Values))
		}
		next := img.launch(t)
		unlockAccounts(t, next, "vault-pass")
		checkNoSystemKeys(t, next, img.keys)
	}
}

func TestUnlockRetriesFailedKeyDeletion(t *testing.T) {
	t.Parallel()
	for _, deleteErr := range []error{errors.New("refused"), core.ErrSecretsUnavailable} {
		t.Run(deleteErr.Error(), func(t *testing.T) {
			t.Parallel()
			m, keys := loadedAccounts(t)
			hooked := &hookedSecrets{Faulty: keys}
			m = reloadAccountsWithKDF(t, m, hooked)
			hooked.deleteErr = deleteErr
			if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
				t.Fatal(err)
			}
			quietAccountPresence(m)
			m = reloadAccountsWithKDF(t, m, hooked)
			unlockAccounts(t, m, "vault-pass")
			if len(keys.Values) != 2 || !hasSecretsID(t, m, "a") || !hasSecretsID(t, m, "b") {
				t.Fatal("a failed deletion lost track of the key")
			}
			hooked.deleteErr = nil
			m = reloadAccountsWithKDF(t, m, hooked)
			unlockAccounts(t, m, "vault-pass")
			checkNoSystemKeys(t, m, keys)
		})
	}
}

func TestUnlockKeepsSystemKeyItCannotReplace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		spoil func(*testing.T, *AccountManager, map[string]string, string)
	}{
		{"broken-wrap", func(t *testing.T, m *AccountManager, _ map[string]string, _ string) {
			editSettingsDB(t, m, "UPDATE account_key_wrap SET wrapped_key = zeroblob(60) WHERE scope = 'a'")
		}},
		{"other-key", func(_ *testing.T, _ *AccountManager, values map[string]string, name string) {
			values[name] = strings.Repeat("ab", 32)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m, keys := loadedAccounts(t)
			hooked := &hookedSecrets{Faulty: keys}
			m = reloadAccountsWithKDF(t, m, hooked)
			name := accountPickleSecret(t, keys, m.Session("a"))
			hooked.deleteErr = errors.New("refused")
			if err := m.EnablePassphrase(t.Context(), "vault-pass"); err != nil {
				t.Fatal(err)
			}
			quietAccountPresence(m)
			hooked.deleteErr = nil
			m.FlushAndStop()
			tc.spoil(t, m, keys.Values, name)
			want := keys.Values[name]
			m = reloadAccountsWithKDF(t, m, hooked)
			if err := m.UnlockPassphrase(t.Context(), "vault-pass"); (err != nil) != (tc.name == "broken-wrap") {
				t.Fatalf("UnlockPassphrase = %v", err)
			}
			quietAccountPresence(m)
			checkOpenAccount(t, m, "b")
			if len(keys.Values) != 1 || keys.Values[name] != want || !hasSecretsID(t, m, "a") || hasSecretsID(t, m, "b") {
				t.Fatalf("system keys after unlock = %d", len(keys.Values))
			}
		})
	}
}

func TestChangePassphraseDoesNotRestoreRemovedVault(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		accounts int
		end      func(*AccountManager, context.Context) error
	}{
		{"disable", 2, func(m *AccountManager, ctx context.Context) error {
			return m.DisablePassphrase(ctx, "vault-pass")
		}},
		{"logout", 1, func(m *AccountManager, ctx context.Context) error {
			_, err := m.LogoutAccount(ctx, "a")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			m, keys := vaultAccounts(t)
			if tc.accounts == 1 {
				if _, err := m.LogoutAccount(ctx, "b"); err != nil {
					t.Fatal(err)
				}
			}
			ended := make(chan struct{})
			// The change asks for these between reading the vault and writing it.
			m.custody.KDFParams = func() (keywrap.Params, error) {
				go func() {
					defer close(ended)
					_ = tc.end(m, ctx)
				}()
				select {
				case <-ended:
				case <-time.After(500 * time.Millisecond):
				}
				return fastKDFParams()
			}
			_ = m.ChangePassphrase(ctx, "vault-pass", "next-pass")
			<-ended
			m.custody.KDFParams = fastKDFParams
			wraps, err := m.globalPrefs.DB().AccountKeyWraps(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if want := m.AccountCount(); m.PassphraseEnabled() && (want == 0 || len(wraps) != want) || !m.PassphraseEnabled() && len(wraps) != 0 {
				t.Fatalf("enabled=%v with %d wraps for %d accounts", m.PassphraseEnabled(), len(wraps), want)
			}
			m = reloadAccountsWithKDF(t, m, keys)
			if m.PassphraseEnabled() {
				if err := m.UnlockPassphrase(ctx, "next-pass"); err != nil {
					t.Fatal(err)
				}
				quietAccountPresence(m)
			}
			if m.HasLockedAccounts() {
				t.Fatal("accounts stay locked")
			}
		})
	}
}

func TestUnlockDoesNotInstallKeyOfRemovedVault(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	// Verifying this passphrase takes long enough to remove the account meanwhile.
	m.custody.KDFParams = func() (keywrap.Params, error) {
		p, err := fastKDFParams()
		p.Time, p.MemoryKiB = 10, 64*1024
		return p, err
	}
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.RemoveLockedAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	unlocked := make(chan struct{})
	go func() {
		defer close(unlocked)
		_ = m.UnlockPassphrase(ctx, "vault-pass")
	}()
	time.Sleep(50 * time.Millisecond)
	_ = m.RemoveLockedAccount(ctx, "a")
	<-unlocked
	quietAccountPresence(m)
	if m.AccountCount() == 0 {
		checkNoVault(t, m)
	} else {
		checkOpenAccount(t, m, "a")
	}
}

func TestEnablePassphraseInstallsNoKeyAfterStop(t *testing.T) {
	t.Parallel()
	m, keys := loadedAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	m = reloadAccountsWithKDF(t, m, hooked)
	stopped := make(chan struct{})
	var once sync.Once
	hooked.beforeDelete = func() {
		once.Do(func() {
			go func() {
				defer close(stopped)
				m.FlushAndStop()
			}()
			for m.passphraseAvailable() != context.Canceled {
				time.Sleep(time.Millisecond)
			}
		})
	}
	if err := m.EnablePassphrase(t.Context(), "vault-pass"); !errors.Is(err, context.Canceled) {
		t.Fatalf("EnablePassphrase = %v, want context.Canceled", err)
	}
	<-stopped
	if m.PassphraseUnlocked() {
		t.Fatal("vault key installed after the manager stopped")
	}
	unlockAccounts(t, reloadAccountsWithKDF(t, m, hooked), "vault-pass")
}

func TestEncryptionDefaultAfterInterruptedChange(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{true, false} {
		// converted is how many accounts were finished when the crash came.
		for converted := range 3 {
			t.Run(fmt.Sprintf("enabled=%v/converted=%d", enabled, converted), func(t *testing.T) {
				t.Parallel()
				ctx := t.Context()
				m, keys := loadedAccounts(t)
				if !enabled {
					if err := m.SetDatabaseEncryption(ctx, true); err != nil {
						t.Fatal(err)
					}
					quietAccountPresence(m)
				}
				change, err := m.custody.PrepareEncryption(ctx, closedAccounts(m.Sessions()), enabled)
				if err != nil {
					t.Fatal(err)
				}
				img := takeCrashImage(t, m, keys)
				change.Rollback()
				if m.DatabaseEncryptionEnabled() == enabled {
					t.Fatal("rollback kept the new default")
				}

				crashed := NewAccountManager(img.dirs, configtest.OpenPrefsStore(t, img.dirs), zerolog.Nop(), img.keys)
				for _, id := range []string{"a", "b"}[:converted] {
					a, err := crashed.closedAccount(id)
					if err != nil {
						t.Fatal(err)
					}
					dbKeys, err := crashed.custody.PrepareDatabases(ctx, a)
					if err != nil {
						t.Fatal(err)
					}
					dbKeys.Clear()
				}

				next := img.launch(t)
				if got := next.DatabaseEncryptionEnabled(); got != enabled {
					t.Fatalf("default after the crash = %v, want %v", got, enabled)
				}
				for _, id := range []string{"a", "b"} {
					checkOpenAccount(t, next, id)
					checkAccountEncryption(t, next.Session(id), enabled)
				}
				added, err := next.BeginAddAccount(ctx)
				if err != nil {
					t.Fatal(err)
				}
				checkAccountEncryption(t, added, enabled)
			})
		}
	}
}

func TestKeyFileLeftByInterruptedEnableDoesNotLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	hooked := &hookedSecrets{Faulty: keys}
	a := m.Session("a")
	name := accountPickleSecret(t, keys, a)
	m.FlushAndStop()
	delete(keys.Values, name)
	if err := config.CleanupAccountDirs(m.baseDirs, "a"); err != nil {
		t.Fatal(err)
	}
	// Secure storage that refuses writes keeps the key in the file.
	keys.WriteErr = core.ErrSecretsUnavailable
	seedStoredAccount(t, a.Dirs, "@a:example.org", keys)
	m = reloadAccountsWithKDF(t, m, hooked)
	var images []crashImage
	hooked.beforeDelete = func() { images = append(images, takeCrashImage(t, m, keys)) }
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)

	next := images[0].launch(t)
	path := filepath.Join(images[0].dirs.Data, "accounts", "a", "pickle.key")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the crash should leave the key file: %v", err)
	}
	unlockAccounts(t, next, "vault-pass")
	if err := next.SetDatabaseEncryption(ctx, true); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(next)
	if err := next.DisablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(next)
	next = reloadAccountsWithKDF(t, next, images[0].keys)
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, next, id)
		checkAccountEncryption(t, next.Session(id), true)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("key file left beside an encrypted database: %v", err)
	}
}

func TestEncryptedAccountWithKeyFile(t *testing.T) {
	t.Parallel()
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprintf("same=%v", same), func(t *testing.T) {
			t.Parallel()
			m, keys := loadedAccounts(t)
			if err := m.SetDatabaseEncryption(t.Context(), true); err != nil {
				t.Fatal(err)
			}
			quietAccountPresence(m)
			a := m.Session("a")
			content := strings.Repeat("ab", 32)
			if same {
				content = keys.Values[accountPickleSecret(t, keys, a)]
			}
			path := filepath.Join(a.Dirs.Data, "pickle.key")
			m.FlushAndStop()
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			account := custody.Account{ID: a.ID, Dirs: a.Dirs}
			if err := m.custody.CheckDatabases(t.Context(), account); (err == nil) != same {
				t.Fatalf("CheckDatabases = %v", err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatalf("the preflight touched the key file: %v", err)
			}
			m = reloadAccounts(t, m, keys)
			checkOpenAccount(t, m, "b")
			_, err := os.Stat(path)
			if gone := errors.Is(err, os.ErrNotExist); (m.Session("a") != nil) != same || gone != same {
				t.Fatalf("open=%v file gone=%v, want both %v", m.Session("a") != nil, gone, same)
			}
		})
	}
}
