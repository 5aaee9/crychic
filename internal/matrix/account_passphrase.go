// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"crychic/internal/custody"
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
	defer m.endEncryptionChange()
	change, err := m.custody.PrepareEnable(ctx, passphrase, closedAccounts(sessions))
	if err != nil {
		return err
	}
	if !m.detachSessions(ctx, sessions) {
		change.Rollback()
		return context.Canceled
	}
	change.Commit()
	return m.reopenSessions(sessions)
}

// UnlockPassphrase unlocks the in-memory vault key and opens all locked accounts
// after running read-only database downgrade preflight checks.
func (m *AccountManager) UnlockPassphrase(ctx context.Context, passphrase string) error {
	if passphrase == "" {
		return keywrap.ErrEmptyPassphrase
	}
	if err := m.unlockVault(ctx, passphrase); err != nil {
		return err
	}
	return m.RetryUnlockAll(ctx)
}

// unlockVault holds pendingMu so that the vault it verified is still the one
// in use when its key is installed.
func (m *AccountManager) unlockVault(ctx context.Context, passphrase string) error {
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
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
	return nil
}

// installUnlock puts the vault key in use unless the manager has stopped,
// which already dropped the key for good.
func (m *AccountManager) installUnlock(unlock *custody.VaultUnlock) bool {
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
	// Disabling or removing the last account in between would delete the vault
	// that this writes back.
	m.pendingMu.Lock()
	defer m.pendingMu.Unlock()
	if err := m.passphraseAvailable(); err != nil {
		return err
	}
	return m.custody.ChangePassphrase(ctx, currentPassphrase, newPassphrase)
}

// passphraseAvailable reports whether the vault may be used or changed. It stays
// so while the caller holds pendingMu.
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

func (m *AccountManager) lockedAccounts() []custody.Account {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var locked []custody.Account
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
		return custody.ErrDatabaseEncryptionUnavailable
	}
	sessions, err := m.beginEncryptionChange(ctx)
	if err != nil {
		return err
	}
	defer m.endEncryptionChange()
	change, err := m.custody.PrepareDisable(ctx, passphrase, closedAccounts(sessions))
	if err != nil {
		return err
	}
	if !m.detachSessions(ctx, sessions) {
		change.Rollback()
		return context.Canceled
	}
	if err := change.Commit(); err != nil {
		return errors.Join(err, m.reopenSessions(sessions))
	}
	return m.reopenSessions(sessions)
}
