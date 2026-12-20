// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/hicli"
	"crychic/internal/keywrap"
	"crychic/internal/secretstore"
)

var (
	ErrPassphraseVaultLocked   = errors.New("passphrase vault is locked")
	ErrPassphraseVaultActive   = errors.New("passphrase vault is already enabled")
	ErrPassphraseVaultInactive = errors.New("passphrase vault is not enabled")
	ErrPassphraseKeyMissing    = errors.New("wrapped account key is missing")
)

// PassphraseEnabled reports whether a device passphrase vault is configured in settings.db.
func (m *AccountManager) PassphraseEnabled() bool {
	if m == nil || m.globalPrefs == nil || m.globalPrefs.DB() == nil {
		return false
	}
	has, err := m.globalPrefs.DB().HasPassphraseVault(context.Background())
	m.warn(err)
	return has
}

// PassphraseUnlocked reports whether the device vault key is currently held in memory.
func (m *AccountManager) PassphraseUnlocked() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.vaultKey) == keywrap.KeySize
}

func (m *AccountManager) newVault(passphrase string) (keywrap.Vault, []byte, error) {
	if m.kdfParams != nil {
		p, err := m.kdfParams()
		if err != nil {
			return keywrap.Vault{}, nil, err
		}
		return keywrap.NewVaultWithParams(passphrase, p)
	}
	return keywrap.NewVault(passphrase)
}

func (m *AccountManager) wrapVault(passphrase string, vaultKey []byte) (keywrap.Vault, error) {
	var (
		p   keywrap.Params
		err error
	)
	if m.kdfParams != nil {
		p, err = m.kdfParams()
	} else {
		p, err = keywrap.DefaultParams()
	}
	if err != nil {
		return keywrap.Vault{}, err
	}
	return keywrap.WrapVaultKey(passphrase, vaultKey, p)
}

func (m *AccountManager) copyVaultKey() ([]byte, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.vaultKey) != keywrap.KeySize {
		return nil, false
	}
	return append([]byte(nil), m.vaultKey...), true
}

func (m *AccountManager) isPassphraseActive() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.passphraseActive
}

func (m *AccountManager) loadAccountRootWithVaultKey(ctx context.Context, accountID string, vaultKey []byte) ([]byte, error) {
	if len(vaultKey) != keywrap.KeySize {
		return nil, ErrPassphraseVaultLocked
	}
	wrapped, found, err := m.globalPrefs.DB().AccountKeyWrap(ctx, accountID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrPassphraseKeyMissing
	}
	return keywrap.UnwrapAccountKey(vaultKey, wrapped, accountID)
}

func (m *AccountManager) loadAccountRootFromVault(ctx context.Context, accountID string) ([]byte, error) {
	vaultKey, ok := m.copyVaultKey()
	if !ok {
		return nil, ErrPassphraseVaultLocked
	}
	defer clear(vaultKey)
	return m.loadAccountRootWithVaultKey(ctx, accountID, vaultKey)
}

func (m *AccountManager) loadKeysWithVaultKey(ctx context.Context, accountID string, mode DatabaseMode, vaultKey []byte) (databaseKeys, error) {
	root, err := m.loadAccountRootWithVaultKey(ctx, accountID, vaultKey)
	if err != nil {
		return databaseKeys{}, err
	}
	if mode == DatabaseEncrypted || mode == DatabaseDisablePending || mode == DatabaseEnablePending {
		return deriveDatabaseKeysWithProtection(root, LocalCredentialProtectionPassphrase)
	}
	return databaseKeys{root: root, protection: LocalCredentialProtectionPassphrase}, nil
}

func (m *AccountManager) checkAccountDatabasesWithVaultKey(ctx context.Context, accountID string, vaultKey []byte) error {
	dirs, err := config.AccountDirs(m.baseDirs, accountID)
	if err != nil {
		return err
	}
	raw, err := m.globalPrefs.DB().DatabaseMode(ctx, accountID)
	if err != nil {
		return err
	}
	mode := DatabaseMode(raw)
	keys, err := m.loadKeysWithVaultKey(ctx, accountID, mode, vaultKey)
	if err != nil {
		return err
	}
	defer keys.clear()
	if mode == DatabaseEnablePending || mode == DatabaseDisablePending {
		return checkMigrationFilesWithKeys(ctx, dirs, keys)
	}
	if err = dbguard.CheckFileWithKey(ctx, filepath.Join(dirs.Data, "matrix.db"), keys.matrix, hicli.DatabaseVersionChecks()...); err != nil {
		return err
	}
	return cache.CheckFileWithKey(ctx, filepath.Join(dirs.Cache, "cache.db"), keys.cache)
}

func (m *AccountManager) createPassphraseDatabaseKeys(ctx context.Context, accountID string, deriveDB bool) (databaseKeys, error) {
	vaultKey, ok := m.copyVaultKey()
	if !ok {
		return databaseKeys{}, ErrPassphraseVaultLocked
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
	if err := m.globalPrefs.DB().SetAccountKeyWrap(ctx, accountID, wrapped); err != nil {
		clear(root)
		return databaseKeys{}, err
	}
	if deriveDB {
		return deriveDatabaseKeysWithProtection(root, LocalCredentialProtectionPassphrase)
	}
	return databaseKeys{root: root, protection: LocalCredentialProtectionPassphrase}, nil
}

func (m *AccountManager) loadKeysForMode(ctx context.Context, accountID string, dirs config.Dirs, mode DatabaseMode) (databaseKeys, error) {
	if m.isPassphraseActive() {
		root, err := m.loadAccountRootFromVault(ctx, accountID)
		if err != nil {
			return databaseKeys{}, err
		}
		if mode == DatabaseEncrypted || mode == DatabaseDisablePending || mode == DatabaseEnablePending {
			return deriveDatabaseKeysWithProtection(root, LocalCredentialProtectionPassphrase)
		}
		return databaseKeys{root: root, protection: LocalCredentialProtectionPassphrase}, nil
	}
	return mode.keys(dirs.Data, m.secrets)
}

func (m *AccountManager) prepareAccountDatabases(ctx context.Context, accountID string, dirs config.Dirs, prefs *config.AccountPrefsStore) (databaseKeys, error) {
	if !m.isPassphraseActive() {
		return prepareAccountDatabases(ctx, dirs, m.secrets, prefs)
	}
	raw, err := prefs.DatabaseMode(ctx)
	mode := DatabaseMode(raw)
	if err != nil {
		return databaseKeys{}, err
	}
	path := filepath.Join(dirs.Data, "matrix.db")
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) && mode == DatabasePlain {
		root, err := m.loadAccountRootFromVault(ctx, accountID)
		if err != nil {
			return databaseKeys{}, err
		}
		return databaseKeys{root: root, protection: LocalCredentialProtectionPassphrase}, nil
	}
	if err != nil {
		return databaseKeys{}, err
	}
	if mode == DatabasePlain && info.Size() > 0 {
		encrypted, err := encryptedHeader(path)
		if err != nil {
			return databaseKeys{}, err
		}
		if encrypted {
			return databaseKeys{}, errors.New("expected a plaintext Matrix database")
		}
	}
	if mode == DatabaseEnablePending || mode == DatabaseDisablePending {
		enabled := mode == DatabaseEnablePending
		keys, err := m.loadKeysForMode(ctx, accountID, dirs, mode)
		if err != nil {
			return databaseKeys{}, err
		}
		err = migrateDatabaseEncryptionWithKeys(ctx, dirs, keys, enabled)
		keys.clear()
		if err != nil {
			return databaseKeys{}, err
		}
		mode = DatabasePlain
		if enabled {
			mode = DatabaseEncrypted
		}
		if err = prefs.SetDatabaseMode(ctx, string(mode)); err != nil {
			return databaseKeys{}, err
		}
	}
	return m.loadKeysForMode(ctx, accountID, dirs, mode)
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

// EnablePassphrase wraps every account's root key under a new device passphrase
// vault, verifies the persisted copy, removes keychain and disk pickle keys,
// and reopens all sessions in passphrase mode.
func (m *AccountManager) EnablePassphrase(ctx context.Context, passphrase string) error {
	if passphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	sessions, err := m.beginEncryptionChange(ctx)
	if err != nil {
		return err
	}
	defer m.wg.Done()
	defer func() { m.mu.Lock(); m.migrating = false; m.mu.Unlock() }()

	db := m.globalPrefs.DB()
	hasVault, err := db.HasPassphraseVault(ctx)
	if err != nil {
		return err
	}
	if hasVault {
		return ErrPassphraseVaultActive
	}

	roots := make(map[string][]byte, len(sessions))
	defer func() {
		for _, root := range roots {
			clear(root)
		}
	}()
	for _, s := range sessions {
		rawMode, err := s.Prefs.DatabaseMode(ctx)
		if err != nil {
			return err
		}
		mode := DatabaseMode(rawMode)
		var root []byte
		if mode == DatabaseEncrypted || mode == DatabaseDisablePending || mode == DatabaseEnablePending {
			keys, err := loadDatabaseKeys(s.Dirs.Data, m.secrets)
			if err != nil {
				return err
			}
			root = append([]byte(nil), keys.root...)
			keys.clear()
		} else {
			root, err = readExistingPickleKey(s.Dirs.Data, m.secrets)
			if err != nil {
				return err
			}
		}
		roots[s.ID] = root
	}

	vault, vaultKey, err := m.newVault(passphrase)
	if err != nil {
		return err
	}
	keepVaultKey := false
	defer func() {
		if !keepVaultKey {
			clear(vaultKey)
		}
	}()

	wraps := make(map[string][]byte, len(sessions))
	for _, s := range sessions {
		w, err := keywrap.WrapAccountKey(vaultKey, roots[s.ID], s.ID)
		if err != nil {
			return err
		}
		wraps[s.ID] = w
	}

	if err := db.EnablePassphraseVault(ctx, vault, wraps); err != nil {
		return err
	}
	if err := verifyPersistedPassphraseVault(ctx, db, passphrase, roots); err != nil {
		m.warn(db.ClearPassphraseVault(context.Background()))
		return err
	}

	m.mu.Lock()
	if m.stopped || ctx.Err() != nil {
		m.mu.Unlock()
		m.warn(db.ClearPassphraseVault(context.Background()))
		return context.Canceled
	}
	m.sessions = nil
	m.mu.Unlock()

	for _, s := range sessions {
		if s.cancelStart != nil {
			s.cancelStart()
		}
		m.stop(s)
	}
	for _, s := range sessions {
		if err := deletePickleKey(s.Dirs.Data, m.secrets); err != nil {
			m.warn(err)
		} else if err := os.Remove(filepath.Join(s.Dirs.Data, "secrets.id")); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.warn(err)
		}
		if err := os.Remove(filepath.Join(s.Dirs.Data, "pickle.key")); err != nil && !errors.Is(err, os.ErrNotExist) {
			m.warn(err)
		}
	}

	m.mu.Lock()
	clear(m.vaultKey)
	m.vaultKey = vaultKey
	m.passphraseActive = true
	keepVaultKey = true
	m.mu.Unlock()

	return m.reopenSessions(sessions)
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

// UnlockPassphrase unlocks the in-memory vault key and opens all locked accounts
// after running read-only database downgrade preflight checks.
func (m *AccountManager) UnlockPassphrase(ctx context.Context, passphrase string) error {
	if passphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	m.mu.RLock()
	stopped, migrating := m.stopped, m.migrating
	m.mu.RUnlock()
	if stopped {
		return context.Canceled
	}
	if migrating {
		return ErrEncryptionBusy
	}
	vault, ok, err := m.globalPrefs.DB().PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPassphraseVaultInactive
	}
	vaultKey, err := keywrap.UnwrapVaultKey(passphrase, vault)
	if err != nil {
		return err
	}
	m.mu.RLock()
	var lockedIDs []string
	for _, e := range m.registry.Accounts {
		if m.sessionLocked(e.ID) == nil {
			lockedIDs = append(lockedIDs, e.ID)
		}
	}
	m.mu.RUnlock()
	for _, id := range lockedIDs {
		if err := m.checkAccountDatabasesWithVaultKey(ctx, id, vaultKey); err != nil {
			if errors.Is(err, dbguard.ErrDatabaseDowngrade) || ctx.Err() != nil {
				clear(vaultKey)
				return err
			}
		}
	}
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		clear(vaultKey)
		return context.Canceled
	}
	clear(m.vaultKey)
	m.vaultKey = vaultKey
	m.passphraseActive = true
	m.mu.Unlock()

	return m.RetryUnlockAll(ctx)
}

// ChangePassphrase verifies currentPassphrase and re-wraps only the device vault
// key under newPassphrase with a fresh salt.
func (m *AccountManager) ChangePassphrase(ctx context.Context, currentPassphrase, newPassphrase string) error {
	if currentPassphrase == "" || newPassphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	m.mu.RLock()
	stopped, migrating := m.stopped, m.migrating
	m.mu.RUnlock()
	if stopped {
		return context.Canceled
	}
	if migrating {
		return ErrEncryptionBusy
	}
	db := m.globalPrefs.DB()
	vault, ok, err := db.PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPassphraseVaultInactive
	}
	vaultKey, err := keywrap.UnwrapVaultKey(currentPassphrase, vault)
	if err != nil {
		return err
	}
	defer clear(vaultKey)
	updated, err := m.wrapVault(newPassphrase, vaultKey)
	if err != nil {
		return err
	}
	if err := db.SetPassphraseVault(ctx, updated); err != nil {
		return err
	}
	stored, ok, err := db.PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("passphrase vault missing after rotation")
	}
	check, err := keywrap.UnwrapVaultKey(newPassphrase, stored)
	if err != nil {
		_ = db.SetPassphraseVault(context.Background(), vault)
		return err
	}
	clear(check)
	return nil
}

// DisablePassphrase verifies passphrase, restores every account's root key to
// system secure storage, clears the passphrase vault, and reopens sessions.
func (m *AccountManager) DisablePassphrase(ctx context.Context, passphrase string) error {
	if passphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	if m.secrets == nil {
		return ErrDatabaseEncryptionUnavailable
	}
	sessions, err := m.beginEncryptionChange(ctx)
	if err != nil {
		return err
	}
	defer m.wg.Done()
	defer func() { m.mu.Lock(); m.migrating = false; m.mu.Unlock() }()

	db := m.globalPrefs.DB()
	vault, ok, err := db.PassphraseVault(ctx)
	if err != nil {
		return err
	}
	if !ok {
		return ErrPassphraseVaultInactive
	}
	vaultKey, err := keywrap.UnwrapVaultKey(passphrase, vault)
	if err != nil {
		return err
	}
	defer clear(vaultKey)

	roots := make(map[string][]byte, len(sessions))
	defer func() {
		for _, root := range roots {
			clear(root)
		}
	}()
	for _, s := range sessions {
		wrapped, found, err := db.AccountKeyWrap(ctx, s.ID)
		if err != nil {
			return err
		}
		if !found {
			return ErrPassphraseKeyMissing
		}
		root, err := keywrap.UnwrapAccountKey(vaultKey, wrapped, s.ID)
		if err != nil {
			return err
		}
		roots[s.ID] = root
	}

	var written []string
	rollback := func() {
		for _, id := range written {
			if idx := slices.IndexFunc(sessions, func(s *AccountSession) bool { return s.ID == id }); idx >= 0 {
				m.warn(deletePickleKey(sessions[idx].Dirs.Data, m.secrets))
			}
		}
	}
	for _, s := range sessions {
		ps, err := secretsForProfile(s.Dirs.Data, m.secrets)
		if err != nil {
			rollback()
			return err
		}
		encoded := hex.EncodeToString(roots[s.ID])
		if err := ps.Set(pickleKeySecret, encoded); err != nil {
			rollback()
			if errors.Is(err, core.ErrSecretsUnavailable) {
				return fmt.Errorf("%w: %w", ErrDatabaseEncryptionUnavailable, err)
			}
			return err
		}
		written = append(written, s.ID)
		gotValue, found, err := ps.Get(pickleKeySecret)
		if err != nil || !found {
			rollback()
			if err == nil {
				err = errors.New("secure storage did not retain pickle key")
			}
			return err
		}
		got, err := decodeSecurePickleKey(gotValue)
		if err != nil || !bytes.Equal(got, roots[s.ID]) {
			clear(got)
			rollback()
			if err == nil {
				err = errors.New("secure storage pickle key verification failed")
			}
			return err
		}
		clear(got)
	}

	m.mu.Lock()
	if m.stopped || ctx.Err() != nil {
		m.mu.Unlock()
		rollback()
		return context.Canceled
	}
	m.sessions = nil
	m.mu.Unlock()

	for _, s := range sessions {
		if s.cancelStart != nil {
			s.cancelStart()
		}
		m.stop(s)
	}
	if err := db.ClearPassphraseVault(context.Background()); err != nil {
		rollback()
		return errors.Join(err, m.reopenSessions(sessions))
	}

	m.mu.Lock()
	clear(m.vaultKey)
	m.vaultKey = nil
	m.passphraseActive = false
	m.mu.Unlock()

	return m.reopenSessions(sessions)
}
