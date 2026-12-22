// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"github.com/liustack/sqlite"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/custody"
	"crychic/internal/dbguard"
	"crychic/internal/hicli/database"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

func fastKDFParams() (keywrap.Params, error) {
	salt := make([]byte, keywrap.SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return keywrap.Params{}, err
	}
	return keywrap.Params{
		Algorithm: keywrap.AlgorithmArgon2idV1,
		Salt:      salt,
		Time:      1,
		MemoryKiB: 8 * 1024,
		Threads:   1,
	}, nil
}

// editSettingsDB runs q against historically on settings.db, for tests that
// corrupt stored state the normal API refuses to write.
func editSettingsDB(t *testing.T, m *AccountManager, q string) {
	t.Helper()
	path := filepath.Join(m.baseDirs.Data, "settings.db")
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), q); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
}

func reloadAccountsWithKDF(t *testing.T, old *AccountManager, keys secretstore.Store) *AccountManager {
	t.Helper()
	old.FlushAndStop()
	m := NewAccountManager(old.baseDirs, old.globalPrefs, zerolog.Nop(), keys)
	m.custody.KDFParams = fastKDFParams
	t.Cleanup(m.FlushAndStop)
	if err := m.LoadLocal(t.Context()); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	return m
}

func TestPassphraseVaultEnableReloadUnlockChangeDisable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams

	if len(keys.Values) != 2 {
		t.Fatalf("expected 2 keychain keys before enabling passphrase, got %d", len(keys.Values))
	}
	if m.PassphraseEnabled() || m.PassphraseUnlocked() {
		t.Fatal("passphrase vault unexpectedly active")
	}

	if err := m.EnablePassphrase(ctx, "initial-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)

	if !m.PassphraseEnabled() || !m.PassphraseUnlocked() {
		t.Fatalf("expected enabled & unlocked, got enabled=%v unlocked=%v", m.PassphraseEnabled(), m.PassphraseUnlocked())
	}
	if got := m.LocalCredentialProtection(); got != custody.LocalCredentialProtectionPassphrase {
		t.Fatalf("LocalCredentialProtection = %v, want Passphrase", got)
	}
	if len(keys.Values) != 0 {
		t.Fatalf("expected keychain keys removed, got %d remaining", len(keys.Values))
	}
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, m, id)
		s := m.Session(id)
		if got := s.Service.LocalCredentialProtection(); got != custody.LocalCredentialProtectionPassphrase {
			t.Fatalf("account %s protection = %v, want Passphrase", id, got)
		}
		if _, err := os.Stat(filepath.Join(s.Dirs.Data, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected pickle.key for %s: %v", id, err)
		}
		if _, err := os.Stat(filepath.Join(s.Dirs.Data, "secrets.id")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected secrets.id for %s: %v", id, err)
		}
	}
	details := m.LocalSecurityDetails(ctx)
	if !details.PassphraseEnabled || !details.PassphraseUnlocked || details.CredentialProtection != custody.LocalCredentialProtectionPassphrase {
		t.Fatalf("unexpected LocalSecurityDetails: %+v", details)
	}

	// Reload: vault must stay locked until the passphrase is supplied.
	m = reloadAccountsWithKDF(t, m, keys)
	if !m.PassphraseEnabled() || m.PassphraseUnlocked() {
		t.Fatalf("after reload: enabled=%v unlocked=%v", m.PassphraseEnabled(), m.PassphraseUnlocked())
	}
	lockedDetails := m.LocalSecurityDetails(ctx)
	if !lockedDetails.PassphraseEnabled || lockedDetails.PassphraseUnlocked || len(lockedDetails.Accounts) != 2 {
		t.Fatalf("unexpected locked LocalSecurityDetails: %+v", lockedDetails)
	}
	for _, acc := range lockedDetails.Accounts {
		if !acc.Locked || acc.CredentialProtection != custody.LocalCredentialProtectionPassphrase {
			t.Fatalf("unexpected locked account details: %+v", acc)
		}
	}
	if !m.HasLockedAccounts() || len(m.Sessions()) != 0 || m.AccountCount() != 2 {
		t.Fatalf("expected 2 locked accounts, got sessions=%d count=%d locked=%v", len(m.Sessions()), m.AccountCount(), m.HasLockedAccounts())
	}
	if err := m.RetryUnlock(ctx, "a"); !errors.Is(err, custody.ErrPassphraseVaultLocked) {
		t.Fatalf("RetryUnlock while locked = %v, want custody.ErrPassphraseVaultLocked", err)
	}
	if err := m.UnlockPassphrase(ctx, "wrong-pass"); !errors.Is(err, keywrap.ErrWrongPassphrase) {
		t.Fatalf("UnlockPassphrase wrong = %v, want ErrWrongPassphrase", err)
	}
	if !m.HasLockedAccounts() || m.PassphraseUnlocked() {
		t.Fatal("wrong passphrase unlocked vault")
	}

	if err := m.UnlockPassphrase(ctx, "initial-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if m.HasLockedAccounts() || !m.PassphraseUnlocked() || m.ActiveAccountID() != "a" {
		t.Fatalf("after unlock: locked=%v unlocked=%v active=%q", m.HasLockedAccounts(), m.PassphraseUnlocked(), m.ActiveAccountID())
	}
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, m, id)
	}

	// Rotate passphrase without touching account key wraps.
	if err := m.ChangePassphrase(ctx, "wrong-pass", "next-pass"); !errors.Is(err, keywrap.ErrWrongPassphrase) {
		t.Fatalf("ChangePassphrase wrong current = %v", err)
	}
	if err := m.ChangePassphrase(ctx, "initial-pass", "next-pass"); err != nil {
		t.Fatal(err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.UnlockPassphrase(ctx, "initial-pass"); !errors.Is(err, keywrap.ErrWrongPassphrase) {
		t.Fatalf("old passphrase accepted after change: %v", err)
	}
	if err := m.UnlockPassphrase(ctx, "next-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)

	// Disable passphrase restores keychain keys and clears vault rows.
	if err := m.DisablePassphrase(ctx, "wrong-pass"); !errors.Is(err, keywrap.ErrWrongPassphrase) {
		t.Fatalf("DisablePassphrase wrong = %v", err)
	}
	if err := m.DisablePassphrase(ctx, "next-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if m.PassphraseEnabled() || m.PassphraseUnlocked() {
		t.Fatalf("vault still active after disable: enabled=%v unlocked=%v", m.PassphraseEnabled(), m.PassphraseUnlocked())
	}
	if got := m.LocalCredentialProtection(); got != custody.LocalCredentialProtectionSystemStorage {
		t.Fatalf("protection after disable = %v, want SystemStorage", got)
	}
	if len(keys.Values) != 2 {
		t.Fatalf("expected 2 keychain keys restored, got %d", len(keys.Values))
	}
	wraps, err := m.globalPrefs.DB().AccountKeyWraps(ctx)
	if err != nil || len(wraps) != 0 {
		t.Fatalf("expected wraps cleared, got (%d, %v)", len(wraps), err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if m.HasLockedAccounts() || len(m.Sessions()) != 2 {
		t.Fatalf("expected automatic unlock after disable, got sessions=%d locked=%v", len(m.Sessions()), m.HasLockedAccounts())
	}
}

func TestPassphraseVaultWithDatabaseEncryption(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("enable-encryption-under-passphrase", func(t *testing.T) {
		t.Parallel()
		m, keys := loadedAccounts(t)
		m.custody.KDFParams = fastKDFParams
		if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
			t.Fatal(err)
		}
		if err := m.SetDatabaseEncryption(ctx, true); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		if len(keys.Values) != 0 {
			t.Fatalf("keychain should remain empty, got %d", len(keys.Values))
		}
		for _, id := range []string{"a", "b"} {
			checkOpenAccount(t, m, id)
			checkAccountEncryption(t, m.Session(id), true)
		}
		m = reloadAccountsWithKDF(t, m, keys)
		if !m.HasLockedAccounts() {
			t.Fatal("expected locked accounts on reload")
		}
		if err := m.UnlockPassphrase(ctx, "vault-pass"); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		for _, id := range []string{"a", "b"} {
			checkOpenAccount(t, m, id)
			checkAccountEncryption(t, m.Session(id), true)
		}
		if err := m.SetDatabaseEncryption(ctx, false); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		for _, id := range []string{"a", "b"} {
			checkOpenAccount(t, m, id)
			checkAccountEncryption(t, m.Session(id), false)
		}
	})

	t.Run("enable-passphrase-when-already-encrypted", func(t *testing.T) {
		t.Parallel()
		m, keys := loadedAccounts(t)
		m.custody.KDFParams = fastKDFParams
		if err := m.SetDatabaseEncryption(ctx, true); err != nil {
			t.Fatal(err)
		}
		if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
			t.Fatal(err)
		}
		if len(keys.Values) != 0 {
			t.Fatalf("expected keychain cleared, got %d", len(keys.Values))
		}
		m = reloadAccountsWithKDF(t, m, keys)
		if err := m.UnlockPassphrase(ctx, "vault-pass"); err != nil {
			t.Fatal(err)
		}
		quietAccountPresence(m)
		for _, id := range []string{"a", "b"} {
			checkOpenAccount(t, m, id)
			checkAccountEncryption(t, m.Session(id), true)
		}
	})
}

func TestPassphraseVaultNewAccountAndCleanup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}

	pending, err := m.BeginAddAccount(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := pending.Service.LocalCredentialProtection(); got != custody.LocalCredentialProtectionPassphrase {
		t.Fatalf("pending account protection = %v, want Passphrase", got)
	}
	if _, ok, err := m.globalPrefs.DB().AccountKeyWrap(ctx, pending.ID); err != nil || !ok {
		t.Fatalf("expected wrap for pending account %s: (%v, %v)", pending.ID, ok, err)
	}
	if len(keys.Values) != 0 {
		t.Fatalf("new account wrote to keychain: %d", len(keys.Values))
	}
	if err := m.CancelPendingAccount(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.globalPrefs.DB().AccountKeyWrap(ctx, pending.ID); err != nil || ok {
		t.Fatalf("expected pending wrap deleted: (%v, %v)", ok, err)
	}

	if _, err := m.LogoutAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.globalPrefs.DB().AccountKeyWrap(ctx, "b"); err != nil || ok {
		t.Fatalf("expected logged-out account wrap deleted: (%v, %v)", ok, err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.UnlockPassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if m.AccountCount() != 1 || m.Session("a") == nil {
		t.Fatalf("unexpected accounts after unlock: count=%d", m.AccountCount())
	}
}

func TestPassphraseVaultRemoveLockedAccountDeletesWrap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.RemoveLockedAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := m.globalPrefs.DB().AccountKeyWrap(ctx, "b"); err != nil || ok {
		t.Fatalf("expected removed locked account wrap deleted: (%v, %v)", ok, err)
	}
	if err := m.UnlockPassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if m.AccountCount() != 1 || m.Session("a") == nil {
		t.Fatalf("unexpected accounts after unlock: count=%d", m.AccountCount())
	}
}

func TestPassphraseVaultDisableFailurePreservesVault(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	keys.WriteErr = core.ErrSecretsUnavailable
	if err := m.DisablePassphrase(ctx, "vault-pass"); !errors.Is(err, custody.ErrDatabaseEncryptionUnavailable) {
		t.Fatalf("DisablePassphrase without secure store = %v, want custody.ErrDatabaseEncryptionUnavailable", err)
	}
	if !m.PassphraseEnabled() || !m.PassphraseUnlocked() || len(keys.Values) != 0 {
		t.Fatalf("failed disable mutated vault or keychain: enabled=%v unlocked=%v keys=%d", m.PassphraseEnabled(), m.PassphraseUnlocked(), len(keys.Values))
	}
	for _, id := range []string{"a", "b"} {
		checkOpenAccount(t, m, id)
	}
}

func TestPassphraseVaultEnableFromLegacyPickleFile(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := accountTestDirs(t)
	accDirs, err := config.AccountDirs(d, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.EnsureDirs(accDirs); err != nil {
		t.Fatal(err)
	}
	seedSvc, err := NewService(accDirs, zerolog.Nop(), state.NewStore(), nil, func() {})
	if err != nil {
		t.Fatal(err)
	}
	if err := seedSvc.LoadLocal(ctx); err != nil {
		seedSvc.Stop()
		t.Fatal(err)
	}
	if err := seedSvc.client.CryptoStore.PutCrossSigningKey(ctx, id.UserID("@a:example.org"), id.XSUsageMaster, "test-master"); err != nil {
		seedSvc.Stop()
		t.Fatal(err)
	}
	if err := seedSvc.client.DB.Account.Put(ctx, &database.Account{UserID: id.UserID("@a:example.org"), DeviceID: "DEV", HomeserverURL: "http://127.0.0.1:1", NextBatch: "s1"}); err != nil {
		seedSvc.Stop()
		t.Fatal(err)
	}
	seedSvc.Stop()
	if _, err := os.Stat(filepath.Join(accDirs.Data, "pickle.key")); err != nil {
		t.Fatalf("expected legacy pickle.key fixture: %v", err)
	}
	p := config.DefaultPreferences()
	p.MemoryCacheMB = 64
	p.MemoryCacheItems = 1024
	prefs := configtest.PrefsStore(t, d.Data, p)
	if err := config.SaveAccountRegistry(ctx, prefs.DB(), config.AccountRegistry{
		ActiveAccountID: "a",
		Accounts:        []config.AccountEntry{{ID: "a"}},
	}); err != nil {
		t.Fatal(err)
	}
	m := NewAccountManager(d, prefs, zerolog.Nop(), nil)
	m.custody.KDFParams = fastKDFParams
	t.Cleanup(m.FlushAndStop)
	if err := m.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)

	if err := m.EnablePassphrase(ctx, "legacy-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	if _, err := os.Stat(filepath.Join(accDirs.Data, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected legacy pickle.key removed, got %v", err)
	}
	if got := m.LocalCredentialProtection(); got != custody.LocalCredentialProtectionPassphrase {
		t.Fatalf("protection = %v, want Passphrase", got)
	}
	m = reloadAccountsWithKDF(t, m, nil)
	if !m.HasLockedAccounts() {
		t.Fatal("expected locked account on reload")
	}
	if err := m.UnlockPassphrase(ctx, "legacy-pass"); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(m)
	checkOpenAccount(t, m, "a")
}

func TestPassphraseVaultUnlockRejectsDowngradeBeforeOpeningAnyAccount(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	bDirs := m.Session("b").Dirs
	m.FlushAndStop()

	raw, err := sqlite.Open(dbguard.FileURI(filepath.Join(bDirs.Data, "matrix.db"), ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, "UPDATE version SET version = 999"); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	reloaded := NewAccountManager(m.baseDirs, m.globalPrefs, zerolog.Nop(), keys)
	reloaded.custody.KDFParams = fastKDFParams
	t.Cleanup(reloaded.FlushAndStop)
	if err := reloaded.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.UnlockPassphrase(ctx, "vault-pass"); !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("UnlockPassphrase with downgraded account b = %v, want ErrDatabaseDowngrade", err)
	}
	if reloaded.PassphraseUnlocked() || len(reloaded.Sessions()) != 0 || !reloaded.HasLockedAccounts() {
		t.Fatalf("downgrade preflight opened accounts or kept vault unlocked: unlocked=%v sessions=%d locked=%v", reloaded.PassphraseUnlocked(), len(reloaded.Sessions()), reloaded.HasLockedAccounts())
	}
}

func TestPassphraseVaultRemoveLastLockedAccountClearsOrphanVault(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	m = reloadAccountsWithKDF(t, m, keys)
	if err := m.RemoveLockedAccount(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if !m.PassphraseEnabled() {
		t.Fatal("removing non-last locked account cleared vault")
	}
	if err := m.RemoveLockedAccount(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if m.PassphraseEnabled() {
		t.Fatal("removing last locked account kept orphaned passphrase vault")
	}
	pending, err := m.BeginAddAccount(ctx)
	if err != nil || pending == nil {
		t.Fatalf("BeginAddAccount after removing all locked accounts = %v", err)
	}
}

func TestPassphraseVaultLoadLocalRejectsInconsistentState(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// A vault configured with no accounts left must block loading rather than
	// silently running as if it did not exist.
	m, keys := loadedAccounts(t)
	m.custody.KDFParams = fastKDFParams
	if err := m.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	m.FlushAndStop()
	editSettingsDB(t, m, "DELETE FROM account_registry")
	reloaded := NewAccountManager(m.baseDirs, m.globalPrefs, zerolog.Nop(), keys)
	reloaded.custody.KDFParams = fastKDFParams
	t.Cleanup(reloaded.FlushAndStop)
	if err := reloaded.LoadLocal(ctx); err == nil {
		t.Fatal("LoadLocal accepted a passphrase vault without accounts")
	}

	// Wrapped account keys without a vault record mean an interrupted disable;
	// refuse rather than read around it.
	m2, keys2 := loadedAccounts(t)
	m2.custody.KDFParams = fastKDFParams
	if err := m2.EnablePassphrase(ctx, "vault-pass"); err != nil {
		t.Fatal(err)
	}
	m2.FlushAndStop()
	editSettingsDB(t, m2, "DELETE FROM passphrase_vault")
	reloaded2 := NewAccountManager(m2.baseDirs, m2.globalPrefs, zerolog.Nop(), keys2)
	t.Cleanup(reloaded2.FlushAndStop)
	if err := reloaded2.LoadLocal(ctx); err == nil {
		t.Fatal("LoadLocal accepted wrapped account keys without a vault")
	}
}
