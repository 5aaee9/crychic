// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/keywrap"
)

var (
	ErrPassphraseVaultLocked   = errors.New("passphrase vault is locked")
	ErrPassphraseVaultActive   = errors.New("passphrase vault is already enabled")
	ErrPassphraseVaultInactive = errors.New("passphrase vault is not enabled")
	ErrPassphraseKeyMissing    = errors.New("wrapped account key is missing")
)

func (c *Custodian) newVault(passphrase string) (keywrap.Vault, []byte, error) {
	p, err := c.KDFParams()
	if err != nil {
		return keywrap.Vault{}, nil, err
	}
	return keywrap.NewVaultWithParams(passphrase, p)
}

func (c *Custodian) wrapVault(passphrase string, vaultKey []byte) (keywrap.Vault, error) {
	p, err := c.KDFParams()
	if err != nil {
		return keywrap.Vault{}, err
	}
	return keywrap.WrapVaultKey(passphrase, vaultKey, p)
}

// openVault reads the stored vault and unwraps its key.
func (c *Custodian) openVault(ctx context.Context, passphrase string) (keywrap.Vault, []byte, error) {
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

func (c *Custodian) createVaultKeys(ctx context.Context, accountID string, deriveDB bool) (Keys, error) {
	vaultKey, err := c.copyVaultKey()
	if err != nil {
		return Keys{}, err
	}
	defer clear(vaultKey)
	root := make([]byte, keywrap.KeySize)
	if _, err := rand.Read(root); err != nil {
		return Keys{}, err
	}
	wrapped, err := keywrap.WrapAccountKey(vaultKey, root, accountID)
	if err != nil {
		clear(root)
		return Keys{}, err
	}
	if err := c.db.SetAccountKeyWrap(ctx, accountID, wrapped); err != nil {
		clear(root)
		return Keys{}, err
	}
	if deriveDB {
		return deriveDatabaseKeys(root, LocalCredentialProtectionPassphrase)
	}
	return Keys{Root: root, Protection: LocalCredentialProtectionPassphrase}, nil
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

// VaultEnable is a stored and verified vault that is not in use yet.
type VaultEnable struct {
	c        *Custodian
	key      []byte
	accounts []Account
}

// PrepareEnable stores a new vault with every account's root key and verifies
// the stored copy. The old copies stay until Commit.
func (c *Custodian) PrepareEnable(ctx context.Context, passphrase string, accounts []Account) (_ *VaultEnable, err error) {
	hasVault, err := c.db.HasPassphraseVault(ctx)
	if err != nil {
		return nil, err
	}
	if hasVault {
		return nil, ErrPassphraseVaultActive
	}
	roots := make(map[string][]byte, len(accounts))
	defer clearRoots(roots)
	for _, a := range accounts {
		root, err := c.systemRoot(ctx, a)
		if err != nil {
			return nil, err
		}
		roots[a.ID] = root
	}
	vault, vaultKey, err := c.newVault(passphrase)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			clear(vaultKey)
		}
	}()
	wraps := make(map[string][]byte, len(accounts))
	for id, root := range roots {
		wraps[id], err = keywrap.WrapAccountKey(vaultKey, root, id)
		if err != nil {
			return nil, err
		}
	}
	if err := c.db.EnablePassphraseVault(ctx, vault, wraps); err != nil {
		return nil, err
	}
	if err := verifyPersistedPassphraseVault(ctx, c.db, passphrase, roots); err != nil {
		c.warn(c.db.ClearPassphraseVault(context.Background()))
		return nil, err
	}
	return &VaultEnable{c: c, key: vaultKey, accounts: accounts}, nil
}

// systemRoot reads an account's root key from outside the vault.
func (c *Custodian) systemRoot(ctx context.Context, a Account) ([]byte, error) {
	mode, err := c.db.DatabaseMode(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if DatabaseMode(mode) == DatabasePlain {
		return readExistingPickleKey(a.Dirs.Data, c.secrets)
	}
	keys, err := loadDatabaseKeys(a.Dirs.Data, c.secrets)
	if err != nil {
		return nil, err
	}
	defer keys.Clear()
	return append([]byte(nil), keys.Root...), nil
}

func clearRoots(roots map[string][]byte) {
	for _, root := range roots {
		clear(root)
	}
}

func (e *VaultEnable) Rollback() {
	e.c.warn(e.c.db.ClearPassphraseVault(context.Background()))
	clear(e.key)
}

// Commit deletes the copies outside the vault and puts the vault in use. Call
// it with every session closed.
func (e *VaultEnable) Commit() {
	c := e.c
	for _, a := range e.accounts {
		if c.secrets != nil {
			c.warn(deleteSystemKey(a.Dirs.Data, c.secrets))
		}
		if err := os.Remove(filepath.Join(a.Dirs.Data, "pickle.key")); err != nil && !errors.Is(err, os.ErrNotExist) {
			c.warn(err)
		}
	}
	c.installVaultKey(e.key)
}

// DeleteSpareKeys deletes the copies of an account's root key that an
// interrupted enable or disable left behind. Call it only once keys have opened
// the account's databases.
func (c *Custodian) DeleteSpareKeys(a Account, keys Keys) error {
	if keys.Root == nil {
		return nil
	}
	return errors.Join(c.deleteSpareSystemKey(a, keys), deleteSpareKeyFile(a.Dirs.Data, keys.Root))
}

func deleteSpareKeyFile(dataDir string, root []byte) error {
	path := filepath.Join(dataDir, "pickle.key")
	spare, err := readPickleKey(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer clear(spare)
	if !bytes.Equal(spare, root) {
		return errors.New("the key file holds a key that opens nothing here")
	}
	return os.Remove(path)
}

func (c *Custodian) deleteSpareSystemKey(a Account, keys Keys) error {
	if keys.Protection != LocalCredentialProtectionPassphrase || c.secrets == nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(a.Dirs.Data, "secrets.id")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	ps, err := secretsForProfile(a.Dirs.Data, c.secrets)
	if err != nil {
		return err
	}
	value, found, err := ps.Get(pickleKeySecret)
	if err != nil {
		return err
	}
	if found {
		spare, err := decodeSecurePickleKey(value)
		if err != nil {
			return err
		}
		defer clear(spare)
		if !bytes.Equal(spare, keys.Root) {
			return errors.New("secure storage holds a key that the vault does not")
		}
	}
	return deleteSystemKey(a.Dirs.Data, c.secrets)
}

// VaultDisable is a set of root keys copied to secure storage while the vault
// is still in use.
type VaultDisable struct {
	c       *Custodian
	written []Account
}

// PrepareDisable copies every account's root key from the vault to secure
// storage and verifies the copies.
func (c *Custodian) PrepareDisable(ctx context.Context, passphrase string, accounts []Account) (*VaultDisable, error) {
	_, vaultKey, err := c.openVault(ctx, passphrase)
	if err != nil {
		return nil, err
	}
	defer clear(vaultKey)
	roots := make(map[string][]byte, len(accounts))
	defer clearRoots(roots)
	for _, a := range accounts {
		keys, err := c.vaultKeys(ctx, a.ID, DatabasePlain, vaultKey)
		if err != nil {
			return nil, err
		}
		roots[a.ID] = keys.Root
	}
	d := &VaultDisable{c: c}
	for _, a := range accounts {
		if err := d.writeRoot(a, roots[a.ID]); err != nil {
			d.Rollback()
			return nil, err
		}
	}
	return d, nil
}

func (d *VaultDisable) writeRoot(a Account, root []byte) error {
	ps, err := secretsForProfile(a.Dirs.Data, d.c.secrets)
	if err != nil {
		return err
	}
	if err := ps.Set(pickleKeySecret, hex.EncodeToString(root)); err != nil {
		if errors.Is(err, core.ErrSecretsUnavailable) {
			return fmt.Errorf("%w: %w", ErrDatabaseEncryptionUnavailable, err)
		}
		return err
	}
	d.written = append(d.written, a)
	value, found, err := ps.Get(pickleKeySecret)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("secure storage did not retain pickle key")
	}
	got, err := decodeSecurePickleKey(value)
	if err != nil {
		return err
	}
	defer clear(got)
	if !bytes.Equal(got, root) {
		return errors.New("secure storage pickle key verification failed")
	}
	return nil
}

// Rollback deletes the copies and leaves the vault in use.
func (d *VaultDisable) Rollback() {
	for _, a := range d.written {
		d.c.warn(DeletePickleKey(a.Dirs.Data, d.c.secrets))
	}
}

// Commit deletes the vault, or rolls back when it cannot. Call it with every
// session closed.
func (d *VaultDisable) Commit() error {
	if err := d.c.db.ClearPassphraseVault(context.Background()); err != nil {
		d.Rollback()
		return err
	}
	d.c.forgetVault()
	return nil
}

// VaultUnlock is a verified vault key that is not in use yet.
type VaultUnlock struct {
	c   *Custodian
	key []byte
}

// PrepareUnlock verifies passphrase and runs the downgrade preflight on every
// locked account. Any other preflight error is left for the account's own
// unlock, so one broken account does not block the rest.
func (c *Custodian) PrepareUnlock(ctx context.Context, passphrase string, locked []Account) (*VaultUnlock, error) {
	_, vaultKey, err := c.openVault(ctx, passphrase)
	if err != nil {
		return nil, err
	}
	for _, a := range locked {
		err := c.checkDatabases(ctx, a, func(mode DatabaseMode) (Keys, error) {
			return c.vaultKeys(ctx, a.ID, mode, vaultKey)
		})
		if err != nil && (errors.Is(err, dbguard.ErrDatabaseDowngrade) || ctx.Err() != nil) {
			clear(vaultKey)
			return nil, err
		}
	}
	return &VaultUnlock{c: c, key: vaultKey}, nil
}

func (u *VaultUnlock) Rollback() { clear(u.key) }

func (u *VaultUnlock) Commit() { u.c.installVaultKey(u.key) }

// ChangePassphrase wraps the vault key again under next with a fresh salt.
// Account key wraps stay as they are.
func (c *Custodian) ChangePassphrase(ctx context.Context, current, next string) error {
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
func (c *Custodian) DropVaultWith(save func(context.Context) error) error {
	if err := c.db.ClearPassphraseVaultInTxn(context.Background(), save); err != nil {
		return err
	}
	c.forgetVault()
	return nil
}
