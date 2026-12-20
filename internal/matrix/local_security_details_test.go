// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/hicli/database"
	"crychic/internal/secretstore"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/state"
)

func TestLocalSecurityDetailsPlainAndEncrypted(t *testing.T) {
	ctx := context.Background()
	dirs := accountTestDirs(t)
	store := &secretstoretest.Memory{
		Backend: secretstore.BackendInfo{
			Kind:      "freedesktop_secret_service",
			Name:      "GNOME Keyring",
			Detail:    "Login",
			Service:   "crychic.moe",
			Available: true,
		},
	}
	accDirs, err := config.AccountDirs(dirs, "a")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.EnsureDirs(accDirs); err != nil {
		t.Fatal(err)
	}
	seedSvc, err := NewService(accDirs, zerolog.Nop(), state.NewStore(), nil, func() {}, store)
	if err != nil {
		t.Fatal(err)
	}
	if err := seedSvc.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	if err := seedSvc.client.CryptoStore.PutCrossSigningKey(ctx, "@alice:example.org", id.XSUsageMaster, "test-master"); err != nil {
		t.Fatal(err)
	}
	if err := seedSvc.client.DB.Account.Put(ctx, &database.Account{UserID: "@alice:example.org", DeviceID: "DEV", HomeserverURL: "http://127.0.0.1:1", NextBatch: "s1"}); err != nil {
		t.Fatal(err)
	}
	seedSvc.Stop()

	settingsDB, err := config.OpenSettingsDB(dirs.Config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = settingsDB.Close() })
	globalPrefs := config.NewPrefsStore(settingsDB, config.DefaultPreferences())
	if err := config.SaveAccountRegistry(ctx, globalPrefs.DB(), config.AccountRegistry{
		ActiveAccountID: "a",
		Accounts: []config.AccountEntry{{
			ID:            "a",
			UserID:        "@alice:example.org",
			DisplayName:   "Alice",
			HomeserverURL: "https://example.org",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	mgr := NewAccountManager(dirs, globalPrefs, zerolog.Nop(), store)
	if err := mgr.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.FlushAndStop)
	quietAccountPresence(mgr)

	plain := mgr.LocalSecurityDetails(ctx)
	if plain.Backend.Name != "GNOME Keyring" || plain.Backend.Detail != "Login" || plain.Backend.Service != "crychic.moe" || !plain.Backend.Available {
		t.Fatalf("Backend = %+v", plain.Backend)
	}
	if plain.DatabaseEncryptionEnabled || plain.Cipher.Active {
		t.Fatalf("expected plaintext before enabling encryption: %+v", plain)
	}
	if len(plain.Accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(plain.Accounts))
	}
	acc := plain.Accounts[0]
	if acc.Locked {
		t.Fatalf("account unexpectedly locked: %+v", acc)
	}
	if acc.SecretProfileID == "" || len(acc.SecretProfileID) != 8 {
		t.Fatalf("SecretProfileID = %q, want 8-char prefix", acc.SecretProfileID)
	}
	if acc.HasLegacyKeyFile {
		t.Fatal("unexpected legacy pickle.key when secure storage is available")
	}
	if len(acc.Databases) != 2 || !acc.Databases[0].Exists || acc.Databases[0].Encrypted || acc.Databases[0].SizeBytes <= 0 {
		t.Fatalf("plain Databases = %+v", acc.Databases)
	}

	if err := mgr.SetDatabaseEncryption(ctx, true); err != nil {
		t.Fatal(err)
	}
	quietAccountPresence(mgr)

	encrypted := mgr.LocalSecurityDetails(ctx)
	if !encrypted.DatabaseEncryptionEnabled {
		t.Fatal("expected DatabaseEncryptionEnabled = true")
	}
	if !encrypted.Cipher.Active || encrypted.Cipher.Version == "" || encrypted.Cipher.PageSize <= 0 || encrypted.Cipher.HMACAlgorithm == "" || encrypted.Cipher.KeyDerivation != "HKDF-SHA256" {
		t.Fatalf("unexpected Cipher params: %+v", encrypted.Cipher)
	}
	if len(encrypted.Accounts) != 1 || len(encrypted.Accounts[0].Databases) != 2 {
		t.Fatalf("encrypted Accounts = %+v", encrypted.Accounts)
	}
	for _, dbFile := range encrypted.Accounts[0].Databases {
		if !dbFile.Exists || !dbFile.Encrypted || dbFile.SizeBytes <= 0 {
			t.Fatalf("expected encrypted db file, got %+v", dbFile)
		}
	}
}

func TestServiceLocalSecurityDetailsWithoutSecureStorage(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dirs := config.Dirs{
		Data:  filepath.Join(base, "data"),
		Cache: filepath.Join(base, "cache"),
	}
	for _, dir := range []string{dirs.Data, dirs.Cache} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	svc, err := NewService(dirs, zerolog.Nop(), state.NewStore(), nil, func() {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)

	details := svc.LocalSecurityDetails(ctx)
	if details.Backend.Available {
		t.Fatalf("expected unavailable backend, got %+v", details.Backend)
	}
	if len(details.Accounts) != 1 || !details.Accounts[0].HasLegacyKeyFile {
		t.Fatalf("expected legacy pickle.key without secure storage, got %+v", details.Accounts)
	}
}
