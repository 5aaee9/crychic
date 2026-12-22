// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/keywrap"
)

// PassphraseEnabled reports whether a device passphrase vault is configured in settings.db.
func (m *AccountManager) PassphraseEnabled() bool {
	if m == nil || m.globalPrefs == nil || m.globalPrefs.DB() == nil {
		return false
	}
	has, err := m.custody.VaultConfigured(context.Background())
	m.warn(err)
	return has
}

// PassphraseUnlocked reports whether the device vault key is currently held in memory.
func (m *AccountManager) PassphraseUnlocked() bool {
	return m != nil && m.custody.VaultUnlocked()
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
			root = append([]byte(nil), keys.Root...)
			keys.Clear()
		} else {
			root, err = readExistingPickleKey(s.Dirs.Data, m.secrets)
			if err != nil {
				return err
			}
		}
		roots[s.ID] = root
	}

	vault, vaultKey, err := m.custody.newVault(passphrase)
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

	m.custody.installVaultKey(vaultKey)
	keepVaultKey = true

	return m.reopenSessions(sessions)
}

// UnlockPassphrase unlocks the in-memory vault key and opens all locked accounts
// after running read-only database downgrade preflight checks.
func (m *AccountManager) UnlockPassphrase(ctx context.Context, passphrase string) error {
	if passphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	if err := m.passphraseAvailable(); err != nil {
		return err
	}
	unlock, err := m.custody.PrepareUnlock(ctx, passphrase, m.lockedAccounts())
	if err != nil {
		return err
	}
	if !m.installUnlock(unlock) {
		return context.Canceled
	}
	return m.RetryUnlockAll(ctx)
}

// installUnlock puts the vault key in use unless the manager has stopped,
// which already dropped the key for good.
func (m *AccountManager) installUnlock(unlock *vaultUnlock) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		unlock.Rollback()
		return false
	}
	unlock.Commit()
	return true
}

// ChangePassphrase verifies currentPassphrase and re-wraps only the device vault
// key under newPassphrase with a fresh salt.
func (m *AccountManager) ChangePassphrase(ctx context.Context, currentPassphrase, newPassphrase string) error {
	if currentPassphrase == "" || newPassphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	if err := m.passphraseAvailable(); err != nil {
		return err
	}
	return m.custody.ChangePassphrase(ctx, currentPassphrase, newPassphrase)
}

func (m *AccountManager) passphraseAvailable() error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.stopped {
		return context.Canceled
	}
	if m.migrating {
		return ErrEncryptionBusy
	}
	return nil
}

func (m *AccountManager) lockedAccounts() []closedAccount {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var locked []closedAccount
	for _, e := range m.registry.Accounts {
		if m.sessionLocked(e.ID) != nil {
			continue
		}
		if a, err := m.closedAccount(e.ID); err == nil {
			locked = append(locked, a)
		}
	}
	return locked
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

	m.custody.forgetVault()

	return m.reopenSessions(sessions)
}
