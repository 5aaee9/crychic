// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"crypto/rand"
	"maps"
	"path/filepath"
	"testing"

	"crychic/internal/config"
	"crychic/internal/config/configtest"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore/secretstoretest"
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

func custodianFixture(t *testing.T) (*Custodian, *secretstoretest.Faulty, []Account) {
	t.Helper()
	store := &secretstoretest.Faulty{}
	c := New(configtest.DB(t, t.TempDir()), store, func(err error) {
		if err != nil {
			t.Error(err)
		}
	})
	c.KDFParams = fastKDFParams
	var accounts []Account
	for _, id := range []string{"a", "b"} {
		a := Account{ID: id, Dirs: config.Dirs{Data: t.TempDir(), Cache: t.TempDir()}}
		if _, secure, err := loadKey(t, filepath.Join(a.Dirs.Data, "pickle.key"), store); err != nil || !secure {
			t.Fatalf("create key: secure=%v err=%v", secure, err)
		}
		accounts = append(accounts, a)
	}
	return c, store, accounts
}

func enableVault(t *testing.T, c *Custodian, accounts []Account) {
	t.Helper()
	enable, err := c.PrepareEnable(t.Context(), "vault-pass", accounts)
	if err != nil {
		t.Fatal(err)
	}
	enable.Commit()
}

func TestVaultChangeRollback(t *testing.T) {
	t.Parallel()
	t.Run("enable", func(t *testing.T) {
		t.Parallel()
		c, store, accounts := custodianFixture(t)
		saved := maps.Clone(store.Values)
		enable, err := c.PrepareEnable(t.Context(), "vault-pass", accounts)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(store.Values, saved) || c.VaultActive() {
			t.Fatal("prepare changed the keys in use")
		}
		enable.Rollback()
		wraps, err := c.db.AccountKeyWraps(t.Context())
		if err != nil || len(wraps) != 0 {
			t.Fatalf("wraps = %d, %v", len(wraps), err)
		}
		if configured, err := c.VaultConfigured(t.Context()); err != nil || configured || c.VaultActive() || !maps.Equal(store.Values, saved) {
			t.Fatalf("rollback kept the vault or lost a key: configured=%v active=%v err=%v", configured, c.VaultActive(), err)
		}
	})
	t.Run("disable", func(t *testing.T) {
		t.Parallel()
		c, store, accounts := custodianFixture(t)
		enableVault(t, c, accounts)
		disable, err := c.PrepareDisable(t.Context(), "vault-pass", accounts)
		if err != nil {
			t.Fatal(err)
		}
		if configured, err := c.VaultConfigured(t.Context()); err != nil || !configured || len(store.Values) != 2 {
			t.Fatalf("prepare: configured=%v keys=%d err=%v", configured, len(store.Values), err)
		}
		disable.Rollback()
		if len(store.Values) != 0 || !c.VaultActive() || !c.VaultUnlocked() {
			t.Fatalf("rollback: keys=%d active=%v unlocked=%v", len(store.Values), c.VaultActive(), c.VaultUnlocked())
		}
		for _, a := range accounts {
			keys, err := c.PrepareDatabases(t.Context(), a)
			if err != nil {
				t.Fatal(err)
			}
			keys.Clear()
		}
	})
}

func TestEncryptionChangeRollback(t *testing.T) {
	t.Parallel()
	c, _, accounts := custodianFixture(t)
	setMode := func(id string, mode DatabaseMode) {
		t.Helper()
		if err := c.db.SetDatabaseMode(t.Context(), id, string(mode)); err != nil {
			t.Fatal(err)
		}
	}
	checkModes := func(wantA, wantB DatabaseMode) {
		t.Helper()
		for id, want := range map[string]DatabaseMode{"a": wantA, "b": wantB} {
			if mode, err := c.db.DatabaseMode(t.Context(), id); err != nil || mode != string(want) {
				t.Fatalf("%s mode = %q, %v; want %q", id, mode, err, want)
			}
		}
	}
	for _, tc := range []struct {
		enabled      bool
		pendA, pendB DatabaseMode
	}{
		{true, DatabaseEncrypted, DatabaseEnablePending},
		{false, DatabaseDisablePending, DatabasePlain},
	} {
		setMode("a", DatabaseEncrypted)
		setMode("b", DatabasePlain)
		change, err := c.PrepareEncryption(t.Context(), accounts, tc.enabled)
		if err != nil {
			t.Fatal(err)
		}
		checkModes(tc.pendA, tc.pendB)
		change.Rollback()
		checkModes(DatabaseEncrypted, DatabasePlain)
		if enabled, err := c.db.DatabaseEncryptionEnabled(t.Context()); err != nil || enabled {
			t.Fatalf("rollback changed the default: %v, %v", enabled, err)
		}
	}
}

func TestVaultKeyCleared(t *testing.T) {
	t.Parallel()
	c, _, accounts := custodianFixture(t)
	checkCleared := func(name string, key []byte) {
		t.Helper()
		if len(key) != keywrap.KeySize || !bytes.Equal(key, make([]byte, keywrap.KeySize)) {
			t.Fatalf("%s left the vault key in memory", name)
		}
	}
	enable, err := c.PrepareEnable(t.Context(), "vault-pass", accounts)
	if err != nil {
		t.Fatal(err)
	}
	enable.Rollback()
	checkCleared("enable rollback", enable.key)

	enableVault(t, c, accounts)
	installed := c.key
	c.Close()
	checkCleared("close", installed)
	if c.VaultUnlocked() || !c.VaultActive() {
		t.Fatalf("after close: unlocked=%v active=%v", c.VaultUnlocked(), c.VaultActive())
	}
	late, err := c.PrepareUnlock(t.Context(), "vault-pass", accounts)
	if err != nil {
		t.Fatal(err)
	}
	late.Commit()
	checkCleared("unlock after close", late.key)
	if c.VaultUnlocked() {
		t.Fatal("a key was installed after close")
	}

	c = New(c.db, c.secrets, c.warn)
	if locked, err := c.LoadVaultState(t.Context(), len(accounts)); err != nil || !locked {
		t.Fatalf("next launch: locked=%v err=%v", locked, err)
	}
	prepareUnlock := func() *VaultUnlock {
		t.Helper()
		unlock, err := c.PrepareUnlock(t.Context(), "vault-pass", accounts)
		if err != nil {
			t.Fatal(err)
		}
		return unlock
	}
	unlock := prepareUnlock()
	unlock.Rollback()
	checkCleared("unlock rollback", unlock.key)
	if c.VaultUnlocked() {
		t.Fatal("rolled back unlock installed its key")
	}

	prepareUnlock().Commit()
	installed = c.key
	prepareUnlock().Commit()
	checkCleared("replacement", installed)

	installed = c.key
	disable, err := c.PrepareDisable(t.Context(), "vault-pass", accounts)
	if err != nil {
		t.Fatal(err)
	}
	if err := disable.Commit(); err != nil {
		t.Fatal(err)
	}
	checkCleared("disable", installed)
	if c.VaultActive() || c.VaultUnlocked() {
		t.Fatal("vault still in use after disable")
	}
}
