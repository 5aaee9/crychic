// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/custody"
	"crychic/internal/instance"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore/secretstoretest"
)

// hookedSecrets runs a hook before each write or delete reaches the store.
type hookedSecrets struct {
	*secretstoretest.Faulty
	beforeSet    func() error
	beforeDelete func()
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
