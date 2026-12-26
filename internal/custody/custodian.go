// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package custody keeps the keys of local account data: the root keys in secure
// storage or a passphrase vault, and the encryption state of the databases.
package custody

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/hicli"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore"
)

// Account names an account whose databases no session has open.
type Account struct {
	ID   string
	Dirs config.Dirs
}

// Custodian holds the device vault key and gives each account the keys of its
// databases, from the vault when one is active and from secure storage otherwise.
type Custodian struct {
	KDFParams func() (keywrap.Params, error)

	db      *config.SettingsDB
	secrets secretstore.Store
	warn    func(error)

	// mu guards the fields below. Nothing else is locked or called under it.
	mu     sync.RWMutex
	key    []byte
	active bool
	closed bool
}

func New(db *config.SettingsDB, secrets secretstore.Store, warn func(error)) *Custodian {
	return &Custodian{KDFParams: keywrap.DefaultParams, db: db, secrets: secrets, warn: warn}
}

// LoadVaultState reads whether a vault is configured for the registered
// accounts and reports whether its key is still missing.
func (c *Custodian) LoadVaultState(ctx context.Context, accounts int) (locked bool, err error) {
	hasVault, err := c.db.HasPassphraseVault(ctx)
	if err != nil {
		return false, err
	}
	if !hasVault {
		// A wrapped account key without a vault cannot be used, and a stale one
		// means an interrupted disable: refuse rather than read around it.
		wraps, err := c.db.AccountKeyWraps(ctx)
		if err != nil {
			return false, err
		}
		if len(wraps) > 0 {
			return false, errors.New("passphrase vault record is missing while wrapped account keys remain")
		}
	} else if accounts == 0 {
		return false, errors.New("passphrase vault is configured without any account")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = hasVault
	return hasVault && len(c.key) != keywrap.KeySize, nil
}

// VaultConfigured reports whether settings.db holds a passphrase vault.
func (c *Custodian) VaultConfigured(ctx context.Context) (bool, error) {
	return c.db.HasPassphraseVault(ctx)
}

// VaultActive reports whether account keys come from the vault.
func (c *Custodian) VaultActive() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.active
}

// VaultUnlocked reports whether the vault key is in memory.
func (c *Custodian) VaultUnlocked() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.key) == keywrap.KeySize
}

// Close clears the vault key for good: a change that is still running can no
// longer install one. The vault stays active.
func (c *Custodian) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.key)
	c.key = nil
	c.closed = true
}

// CanEncrypt reports whether there is a place to keep database keys.
func (c *Custodian) CanEncrypt() bool {
	return c.VaultActive() || c.secrets != nil
}

// installVaultKey takes ownership of key.
func (c *Custodian) installVaultKey(key []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = true
	if c.closed {
		clear(key)
		return
	}
	clear(c.key)
	c.key = key
}

func (c *Custodian) forgetVault() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.key)
	c.key = nil
	c.active = false
}

func (c *Custodian) copyVaultKey() ([]byte, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.key) != keywrap.KeySize {
		return nil, ErrPassphraseVaultLocked
	}
	return append([]byte(nil), c.key...), nil
}

// vaultKeys unwraps the root key of an account with vaultKey and derives its
// database keys unless mode is plain.
func (c *Custodian) vaultKeys(ctx context.Context, accountID string, mode DatabaseMode, vaultKey []byte) (Keys, error) {
	wrapped, found, err := c.db.AccountKeyWrap(ctx, accountID)
	if err != nil {
		return Keys{}, err
	}
	if !found {
		return Keys{}, ErrPassphraseKeyMissing
	}
	root, err := keywrap.UnwrapAccountKey(vaultKey, wrapped, accountID)
	if err != nil {
		return Keys{}, err
	}
	if mode == DatabasePlain {
		return Keys{Root: root, Protection: LocalCredentialProtectionPassphrase}, nil
	}
	return deriveDatabaseKeys(root, LocalCredentialProtectionPassphrase)
}

func (c *Custodian) keysForMode(ctx context.Context, a Account, mode DatabaseMode) (Keys, error) {
	if !c.VaultActive() {
		return SystemKeys(a.Dirs.Data, c.secrets, mode)
	}
	vaultKey, err := c.copyVaultKey()
	if err != nil {
		return Keys{}, err
	}
	defer clear(vaultKey)
	return c.vaultKeys(ctx, a.ID, mode, vaultKey)
}

// DatabaseKeys loads the keys account a opens its databases with. It returns
// none for plaintext databases outside a vault.
func (c *Custodian) DatabaseKeys(ctx context.Context, a Account) (Keys, error) {
	mode, err := c.db.DatabaseMode(ctx, a.ID)
	if err != nil {
		return Keys{}, err
	}
	return c.keysForMode(ctx, a, DatabaseMode(mode))
}

// derivedKeys loads the database keys whatever the mode is. SystemKeys returns
// none for a pending enable, and a nil key would pass a plaintext file off as
// converted.
func (c *Custodian) derivedKeys(ctx context.Context, a Account) (Keys, error) {
	return c.keysForMode(ctx, a, DatabaseEncrypted)
}

// CheckDatabases refuses databases newer than this build supports. It opens
// them read-only.
func (c *Custodian) CheckDatabases(ctx context.Context, a Account) error {
	return c.checkDatabases(ctx, a, func(mode DatabaseMode) (Keys, error) {
		if mode.pending() {
			return c.derivedKeys(ctx, a)
		}
		return c.keysForMode(ctx, a, mode)
	})
}

func (c *Custodian) checkDatabases(ctx context.Context, a Account, load func(DatabaseMode) (Keys, error)) error {
	raw, err := c.db.DatabaseMode(ctx, a.ID)
	if err != nil {
		return err
	}
	mode := DatabaseMode(raw)
	keys, err := load(mode)
	if err != nil {
		return err
	}
	defer keys.Clear()
	if mode.pending() {
		return checkMigrationFiles(ctx, a.Dirs, keys)
	}
	if err = dbguard.CheckFileWithKey(ctx, filepath.Join(a.Dirs.Data, "matrix.db"), keys.Matrix, hicli.DatabaseVersionChecks()...); err != nil {
		return err
	}
	return cache.CheckFileWithKey(ctx, filepath.Join(a.Dirs.Cache, "cache.db"), keys.Cache)
}

// CheckDatabasesCurrent is CheckDatabases for a caller that must not change
// the databases: it also refuses those that wait for an upgrade or a change
// of their encryption, with dbguard.ErrUpgradePending.
func (c *Custodian) CheckDatabasesCurrent(ctx context.Context, a Account) error {
	raw, err := c.db.DatabaseMode(ctx, a.ID)
	if err != nil {
		return err
	}
	mode := DatabaseMode(raw)
	if mode.pending() {
		return dbguard.ErrUpgradePending
	}
	keys, err := c.keysForMode(ctx, a, mode)
	if err != nil {
		return err
	}
	defer keys.Clear()
	if err := dbguard.CheckFileCurrent(ctx, filepath.Join(a.Dirs.Data, "matrix.db"), keys.Matrix, hicli.DatabaseVersionChecks()...); err != nil {
		return err
	}
	return cache.CheckFileCurrent(ctx, filepath.Join(a.Dirs.Cache, "cache.db"), keys.Cache)
}

// PrepareDatabases finishes a pending migration and returns the keys to open
// the databases with.
func (c *Custodian) PrepareDatabases(ctx context.Context, a Account) (Keys, error) {
	raw, err := c.db.DatabaseMode(ctx, a.ID)
	if err != nil {
		return Keys{}, err
	}
	mode := DatabaseMode(raw)
	path := filepath.Join(a.Dirs.Data, "matrix.db")
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) && mode == DatabasePlain {
		return c.keysForMode(ctx, a, mode)
	}
	if err != nil {
		return Keys{}, err
	}
	// A lost journal must not create a plaintext cache or fallback pickle key.
	if mode == DatabasePlain && info.Size() > 0 {
		encrypted, err := EncryptedHeader(path)
		if err != nil {
			return Keys{}, err
		}
		if encrypted {
			return Keys{}, errors.New("expected a plaintext Matrix database")
		}
	}
	if mode.pending() {
		enabled := mode == DatabaseEnablePending
		if err := c.migrateDatabases(ctx, a, enabled); err != nil {
			return Keys{}, err
		}
		mode = DatabasePlain
		if enabled {
			mode = DatabaseEncrypted
		}
		if err := c.db.SetDatabaseMode(ctx, a.ID, string(mode)); err != nil {
			return Keys{}, err
		}
	}
	return c.keysForMode(ctx, a, mode)
}

func (c *Custodian) migrateDatabases(ctx context.Context, a Account, enabled bool) error {
	keys, err := c.derivedKeys(ctx, a)
	if err != nil {
		return err
	}
	defer keys.Clear()
	return migrateDatabaseEncryption(ctx, a.Dirs, keys, enabled)
}

// CreateKeys creates the keys of a new account in the device's default mode.
// It returns none when the account will keep plaintext databases outside a
// vault.
func (c *Custodian) CreateKeys(ctx context.Context, a Account) (Keys, error) {
	enabled, err := c.db.DatabaseEncryptionEnabled(ctx)
	if err != nil {
		return Keys{}, err
	}
	var keys Keys
	switch {
	case c.VaultActive():
		keys, err = c.createVaultKeys(ctx, a.ID, enabled)
	case enabled:
		keys, err = createSecureDatabaseKeys(a.Dirs.Data, c.secrets)
	}
	if err != nil || !enabled {
		return keys, err
	}
	if err := c.db.SetDatabaseMode(ctx, a.ID, string(DatabaseEncrypted)); err != nil {
		keys.Clear()
		return Keys{}, err
	}
	return keys, nil
}
