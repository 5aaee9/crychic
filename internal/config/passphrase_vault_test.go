// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"

	"crychic/internal/keywrap"
)

func testVault(t *testing.T, passphrase string) (keywrap.Vault, []byte) {
	t.Helper()
	salt := make([]byte, keywrap.SaltSize)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	p := keywrap.Params{
		Algorithm: keywrap.AlgorithmArgon2idV1,
		Salt:      salt,
		Time:      1,
		MemoryKiB: 8 * 1024,
		Threads:   1,
	}
	v, key, err := keywrap.NewVaultWithParams(passphrase, p)
	if err != nil {
		t.Fatal(err)
	}
	return v, key
}

func TestPassphraseVaultPersistenceAndCleanup(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := openTestDB(t, dir)

	if has, err := db.HasPassphraseVault(ctx); err != nil || has {
		t.Fatalf("empty HasPassphraseVault = (%v, %v)", has, err)
	}
	if _, ok, err := db.PassphraseVault(ctx); err != nil || ok {
		t.Fatalf("empty PassphraseVault = (%v, %v)", ok, err)
	}
	if _, ok, err := db.AccountKeyWrap(ctx, "a"); err != nil || ok {
		t.Fatalf("empty AccountKeyWrap = (%v, %v)", ok, err)
	}

	vault, vaultKey := testVault(t, "initial")
	rootA := make([]byte, keywrap.KeySize)
	rootB := make([]byte, keywrap.KeySize)
	if _, err := rand.Read(rootA); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(rootB); err != nil {
		t.Fatal(err)
	}
	wrapA, err := keywrap.WrapAccountKey(vaultKey, rootA, "a")
	if err != nil {
		t.Fatal(err)
	}
	wrapB, err := keywrap.WrapAccountKey(vaultKey, rootB, "b")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.EnablePassphraseVault(ctx, vault, map[string][]byte{"a": wrapA, "b": wrapB}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openTestDB(t, dir)
	if has, err := db.HasPassphraseVault(ctx); err != nil || !has {
		t.Fatalf("HasPassphraseVault after reopen = (%v, %v)", has, err)
	}
	loadedVault, ok, err := db.PassphraseVault(ctx)
	if err != nil || !ok {
		t.Fatalf("PassphraseVault after reopen = (%v, %v)", ok, err)
	}
	gotKey, err := keywrap.UnwrapVaultKey("initial", loadedVault)
	if err != nil || !bytes.Equal(gotKey, vaultKey) {
		t.Fatalf("UnwrapVaultKey mismatch: %v", err)
	}
	gotWrapA, ok, err := db.AccountKeyWrap(ctx, "a")
	if err != nil || !ok || !bytes.Equal(gotWrapA, wrapA) {
		t.Fatalf("AccountKeyWrap(a) = (%v, %v)", ok, err)
	}
	all, err := db.AccountKeyWraps(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("AccountKeyWraps = (%d, %v)", len(all), err)
	}

	// Password rotation replaces only the vault row.
	rotated, err := keywrap.WrapVaultKey("rotated", vaultKey, vault.Params)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetPassphraseVault(ctx, rotated); err != nil {
		t.Fatal(err)
	}
	loadedVault, ok, err = db.PassphraseVault(ctx)
	if err != nil || !ok {
		t.Fatalf("rotated PassphraseVault = (%v, %v)", ok, err)
	}
	if _, err := keywrap.UnwrapVaultKey("rotated", loadedVault); err != nil {
		t.Fatalf("rotated unwrap failed: %v", err)
	}
	if gotWrapB, ok, err := db.AccountKeyWrap(ctx, "b"); err != nil || !ok || !bytes.Equal(gotWrapB, wrapB) {
		t.Fatalf("AccountKeyWrap(b) changed after rotation: (%v, %v)", ok, err)
	}

	if _, err := keywrap.UnwrapAccountKey(gotKey, all["b"], "a"); !errors.Is(err, keywrap.ErrUnwrapFailed) {
		t.Fatalf("using b's stored key for a = %v", err)
	}

	// DeleteOtherAccounts removes stale wrapped keys while preserving vault and kept accounts.
	if err := db.DeleteOtherAccounts(ctx, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.AccountKeyWrap(ctx, "b"); err != nil || ok {
		t.Fatalf("expected b deleted, got (%v, %v)", ok, err)
	}
	if _, ok, err := db.AccountKeyWrap(ctx, "a"); err != nil || !ok {
		t.Fatalf("expected a preserved, got (%v, %v)", ok, err)
	}
	if has, err := db.HasPassphraseVault(ctx); err != nil || !has {
		t.Fatalf("expected vault preserved, got (%v, %v)", has, err)
	}

	if err := db.DeleteAccountKeyWrap(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.AccountKeyWrap(ctx, "a"); err != nil || ok {
		t.Fatalf("expected a deleted, got (%v, %v)", ok, err)
	}
	if err := db.SetAccountKeyWrap(ctx, "c", wrapA); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearPassphraseVault(ctx); err != nil {
		t.Fatal(err)
	}
	if has, err := db.HasPassphraseVault(ctx); err != nil || has {
		t.Fatalf("expected vault cleared, got (%v, %v)", has, err)
	}
	if all, err := db.AccountKeyWraps(ctx); err != nil || len(all) != 0 {
		t.Fatalf("expected wraps cleared, got (%d, %v)", len(all), err)
	}
}

func TestPassphraseVaultValidation(t *testing.T) {
	ctx := t.Context()
	db := openTestDB(t, t.TempDir())
	if err := db.SetPassphraseVault(ctx, keywrap.Vault{}); !errors.Is(err, keywrap.ErrInvalidParams) {
		t.Fatalf("empty vault = %v, want ErrInvalidParams", err)
	}
	vault, _ := testVault(t, "pw")
	if err := db.EnablePassphraseVault(ctx, vault, map[string][]byte{GlobalScope: {1}}); err == nil {
		t.Fatal("expected error for global scope wrap")
	}
	if err := db.SetAccountKeyWrap(ctx, "a", nil); err == nil {
		t.Fatal("expected error for empty wrapped key")
	}
}

func TestPassphraseVaultRejectsUnknownVersion(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	v, _ := testVault(t, "pw")
	v.Version++
	if err := db.SetPassphraseVault(t.Context(), v); !errors.Is(err, keywrap.ErrInvalidParams) {
		t.Fatalf("storing unknown version = %v", err)
	}
}
