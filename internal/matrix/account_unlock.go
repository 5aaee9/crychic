// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"

	"crychic/internal/config"
	"crychic/internal/dbguard"
	"crychic/internal/keywrap"
)

func selectAvailableAccount(reg *config.AccountRegistry, sessions []*AccountSession) {
	if len(sessions) == 0 {
		reg.ActiveAccountID = ""
		return
	}
	if !slices.ContainsFunc(sessions, func(s *AccountSession) bool { return s.ID == reg.ActiveAccountID }) {
		reg.ActiveAccountID = sessions[0].ID
	}
}

// RetryUnlock restores a registered account without changing an existing workspace.
func (m *AccountManager) RetryUnlock(ctx context.Context, accountID string) error {
	m.mu.Lock()
	if m.stopped {
		m.mu.Unlock()
		return context.Canceled
	}
	if m.migrating {
		m.mu.Unlock()
		return ErrEncryptionBusy
	}
	if m.unlocking[accountID] || m.sessionLocked(accountID) != nil {
		m.mu.Unlock()
		return nil
	}
	if !slices.ContainsFunc(m.registry.Accounts, func(e config.AccountEntry) bool { return e.ID == accountID }) {
		m.mu.Unlock()
		return ErrAccountNotFound
	}
	if m.unlocking == nil {
		m.unlocking = make(map[string]bool)
	}
	m.unlocking[accountID] = true
	m.wg.Add(1)
	m.mu.Unlock()
	defer m.wg.Done()
	m.changed(accountID)
	defer func() {
		m.mu.Lock()
		delete(m.unlocking, accountID)
		m.mu.Unlock()
		m.changed(accountID)
	}()
	if err := m.checkAccountDatabases(ctx, accountID); err != nil {
		return err
	}
	s, err := m.openSession(ctx, accountID, false, false)
	if err != nil {
		return err
	}
	installed := false
	defer func() {
		if !installed {
			m.stop(s)
		}
	}()
	if !s.account().LoggedIn {
		return errors.New("registered account has no local session")
	}
	m.mu.Lock()
	if m.stopped || ctx.Err() != nil {
		m.mu.Unlock()
		return context.Canceled
	}
	reg := m.registry.Clone()
	prev := reg.ActiveAccountID
	if len(m.sessions) == 0 {
		reg.ActiveAccountID = accountID
	}
	for i, e := range reg.Accounts {
		if e.ID == accountID {
			reg.Accounts[i] = s.entry()
			break
		}
	}
	if err = m.saveLocked(reg); err != nil {
		m.mu.Unlock()
		return err
	}
	m.sessions = append(m.sessions, s)
	installed = true
	m.budgetsLocked()
	if m.run != nil {
		m.startLocked(s)
	}
	m.mu.Unlock()
	if prev != reg.ActiveAccountID {
		m.activeChanged(prev, reg.ActiveAccountID)
	}
	return nil
}

func (m *AccountManager) RetryUnlockAll(ctx context.Context) error {
	m.mu.RLock()
	var ids []string
	for _, e := range m.registry.Accounts {
		if m.sessionLocked(e.ID) == nil {
			ids = append(ids, e.ID)
		}
	}
	m.mu.RUnlock()
	var errs []error
	for _, id := range ids {
		if err := m.RetryUnlock(ctx, id); err != nil {
			if errors.Is(err, dbguard.ErrDatabaseDowngrade) {
				return err
			}
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (m *AccountManager) RemoveLockedAccount(ctx context.Context, accountID string) error {
	m.mu.Lock()
	switch {
	case m.stopped || ctx.Err() != nil:
		m.mu.Unlock()
		return context.Canceled
	case m.migrating || m.unlocking[accountID]:
		m.mu.Unlock()
		return ErrEncryptionBusy
	case m.sessionLocked(accountID) != nil:
		m.mu.Unlock()
		return errors.New("account is not locked")
	}
	reg := m.registry.Clone()
	reg.Accounts = slices.DeleteFunc(reg.Accounts, func(e config.AccountEntry) bool { return e.ID == accountID })
	if len(reg.Accounts) == len(m.registry.Accounts) {
		m.mu.Unlock()
		return ErrAccountNotFound
	}
	reg.Normalize()
	selectAvailableAccount(&reg, m.sessions)
	err := m.saveLocked(reg)
	clearOrphanVault := err == nil && len(reg.Accounts) == 0 && m.passphraseActive && len(m.vaultKey) != keywrap.KeySize
	if clearOrphanVault {
		m.passphraseActive = false
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if clearOrphanVault {
		m.warn(m.globalPrefs.DB().ClearPassphraseVault(context.Background()))
	}
	if dirs, err := config.AccountDirs(m.baseDirs, accountID); err == nil {
		m.warn(deletePickleKey(dirs.Data, m.secrets))
	}
	err = m.cleanupAccount(accountID)
	m.changed(accountID)
	return err
}
