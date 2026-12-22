// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore"
)

var (
	ErrPassphraseVaultLocked   = errors.New("passphrase vault is locked")
	ErrPassphraseVaultActive   = errors.New("passphrase vault is already enabled")
	ErrPassphraseVaultInactive = errors.New("passphrase vault is not enabled")
	ErrPassphraseKeyMissing    = errors.New("wrapped account key is missing")
)

func (c *custodian) newVault(passphrase string) (keywrap.Vault, []byte, error) {
	p, err := c.KDFParams()
	if err != nil {
		return keywrap.Vault{}, nil, err
	}
	return keywrap.NewVaultWithParams(passphrase, p)
}

func (c *custodian) wrapVault(passphrase string, vaultKey []byte) (keywrap.Vault, error) {
	p, err := c.KDFParams()
	if err != nil {
		return keywrap.Vault{}, err
	}
	return keywrap.WrapVaultKey(passphrase, vaultKey, p)
}

// openVault reads the stored vault and unwraps its key.
func (c *custodian) openVault(ctx context.Context, passphrase string) (keywrap.Vault, []byte, error) {
	vault, ok, err := c.db.PassphraseVault(ctx)
	if err != nil {
		return keywrap.Vault{}, nil, err
	}
	if !ok {
		return keywrap.Vault{}, nil, ErrPassphraseVaultInactive
	}
	vaultKey, err := keywrap.UnwrapVaultKey(passphrase, vault)
	return vault, vaultKey, err
}

func (c *custodian) createVaultKeys(ctx context.Context, accountID string, deriveDB bool) (databaseKeys, error) {
	vaultKey, err := c.copyVaultKey()
	if err != nil {
		return databaseKeys{}, err
	}
	defer clear(vaultKey)
	root := make([]byte, keywrap.KeySize)
	if _, err := rand.Read(root); err != nil {
		return databaseKeys{}, err
	}
	wrapped, err := keywrap.WrapAccountKey(vaultKey, root, accountID)
	if err != nil {
		clear(root)
		return databaseKeys{}, err
	}
	if err := c.db.SetAccountKeyWrap(ctx, accountID, wrapped); err != nil {
		clear(root)
		return databaseKeys{}, err
	}
	if deriveDB {
		return deriveDatabaseKeys(root, LocalCredentialProtectionPassphrase)
	}
	return databaseKeys{Root: root, Protection: LocalCredentialProtectionPassphrase}, nil
}

// readExistingPickleKey reads an account's 32-byte root key without writing to
// secure storage or disk.
func readExistingPickleKey(dataDir string, store secretstore.Store) ([]byte, error) {
	legacyPath := filepath.Join(dataDir, "pickle.key")
	legacyKey, legacyErr := readPickleKey(legacyPath)
	if legacyErr != nil && !errors.Is(legacyErr, os.ErrNotExist) {
		return nil, legacyErr
	}
	defer func() {
		if legacyKey != nil {
			clear(legacyKey)
		}
	}()

	var secureKey []byte
	if store != nil {
		if _, err := os.Stat(filepath.Join(dataDir, "secrets.id")); err == nil {
			ps, err := secretsForProfile(dataDir, store)
			if err != nil {
				return nil, err
			}
			value, ok, err := ps.Get(pickleKeySecret)
			switch {
			case errors.Is(err, core.ErrSecretsUnavailable):
			case err != nil:
				return nil, fmt.Errorf("read pickle key from secure storage: %w", err)
			case ok:
				secureKey, err = decodeSecurePickleKey(value)
				if err != nil {
					return nil, err
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if secureKey != nil {
		if legacyKey != nil && !bytes.Equal(legacyKey, secureKey) {
			clear(secureKey)
			return nil, errors.New("legacy and secure pickle keys differ")
		}
		return secureKey, nil
	}
	if legacyKey != nil {
		return append([]byte(nil), legacyKey...), nil
	}
	return nil, errors.New("pickle key is missing")
}

func verifyPersistedPassphraseVault(ctx context.Context, db *config.SettingsDB, passphrase string, roots map[string][]byte) error {
	stored, ok, err := db.PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("passphrase vault missing after write")
	}
	vaultKey, err := keywrap.UnwrapVaultKey(passphrase, stored)
	if err != nil {
		return err
	}
	defer clear(vaultKey)
	for accountID, want := range roots {
		wrapped, ok, err := db.AccountKeyWrap(ctx, accountID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrPassphraseKeyMissing
		}
		got, err := keywrap.UnwrapAccountKey(vaultKey, wrapped, accountID)
		if err != nil {
			return err
		}
		match := bytes.Equal(got, want)
		clear(got)
		if !match {
			return errors.New("persisted account key mismatch")
		}
	}
	return nil
}

// vaultUnlock is a verified vault key that is not in use yet.
type vaultUnlock struct {
	c   *custodian
	key []byte
}

// PrepareUnlock verifies passphrase and runs the downgrade preflight on every
// locked account. Any other preflight error is left for the account's own
// unlock, so one broken account does not block the rest.
func (c *custodian) PrepareUnlock(ctx context.Context, passphrase string, locked []closedAccount) (*vaultUnlock, error) {
	_, vaultKey, err := c.openVault(ctx, passphrase)
	if err != nil {
		return nil, err
	}
	for _, a := range locked {
		err := c.checkDatabases(ctx, a, func(mode DatabaseMode) (databaseKeys, error) {
			return c.vaultKeys(ctx, a.ID, mode, vaultKey)
		})
		if err != nil && (errors.Is(err, dbguard.ErrDatabaseDowngrade) || ctx.Err() != nil) {
			clear(vaultKey)
			return nil, err
		}
	}
	return &vaultUnlock{c: c, key: vaultKey}, nil
}

func (u *vaultUnlock) Rollback() { clear(u.key) }

func (u *vaultUnlock) Commit() { u.c.installVaultKey(u.key) }

// ChangePassphrase wraps the vault key again under next with a fresh salt.
// Account key wraps stay as they are.
func (c *custodian) ChangePassphrase(ctx context.Context, current, next string) error {
	vault, vaultKey, err := c.openVault(ctx, current)
	if err != nil {
		return err
	}
	defer clear(vaultKey)
	updated, err := c.wrapVault(next, vaultKey)
	if err != nil {
		return err
	}
	if err := c.db.SetPassphraseVault(ctx, updated); err != nil {
		return err
	}
	stored, ok, err := c.db.PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("passphrase vault missing after rotation")
	}
	check, err := keywrap.UnwrapVaultKey(next, stored)
	if err != nil {
		_ = c.db.SetPassphraseVault(context.Background(), vault)
		return err
	}
	clear(check)
	return nil
}

// DropVaultWith clears the vault in the same transaction as save, so a crash
// cannot leave a vault without accounts.
func (c *custodian) DropVaultWith(save func(context.Context) error) error {
	if err := c.db.ClearPassphraseVaultInTxn(context.Background(), save); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active = false
	return nil
}
