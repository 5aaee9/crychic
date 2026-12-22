// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "context"

// encryptionChange is a recorded intent to convert the databases of accounts.
type encryptionChange struct {
	c        *custodian
	accounts []closedAccount
	previous map[string]DatabaseMode
	enabled  bool
}

// SetEncryptionDefault sets the mode new accounts start in.
func (c *custodian) SetEncryptionDefault(ctx context.Context, enabled bool) error {
	return c.db.SetDatabaseEncryptionEnabled(ctx, enabled)
}

// PrepareEncryption proves that every key the change needs loads, then marks
// the accounts to convert as pending. A pending account is finished by
// PrepareDatabases if the change never commits.
func (c *custodian) PrepareEncryption(ctx context.Context, accounts []closedAccount, enabled bool) (*encryptionChange, error) {
	e := &encryptionChange{c: c, accounts: accounts, previous: make(map[string]DatabaseMode, len(accounts)), enabled: enabled}
	for _, a := range accounts {
		raw, err := c.db.DatabaseMode(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		mode := DatabaseMode(raw)
		e.previous[a.ID] = mode
		if enabled || mode == DatabaseEncrypted || mode == DatabaseDisablePending {
			keys, err := c.derivedKeys(ctx, a)
			if err != nil {
				return nil, err
			}
			keys.Clear()
		}
	}
	pending := DatabaseDisablePending
	if enabled {
		pending = DatabaseEnablePending
	}
	for i, a := range accounts {
		if e.previous[a.ID] == e.target() {
			continue
		}
		if err := c.db.SetDatabaseMode(ctx, a.ID, string(pending)); err != nil {
			for _, old := range accounts[:i] {
				e.restore(old)
			}
			return nil, err
		}
	}
	return e, nil
}

func (e *encryptionChange) target() DatabaseMode {
	if e.enabled {
		return DatabaseEncrypted
	}
	return DatabasePlain
}

func (e *encryptionChange) restore(a closedAccount) {
	if previous := e.previous[a.ID]; previous != e.target() {
		e.c.warn(e.c.db.SetDatabaseMode(context.Background(), a.ID, string(previous)))
	}
}

// Rollback gives every account its previous mode back.
func (e *encryptionChange) Rollback() {
	for _, a := range e.accounts {
		e.restore(a)
	}
}

// Commit converts the databases, then sets the default for new accounts. After
// a failure the remaining accounts keep their previous mode. Call it with every
// session closed.
func (e *encryptionChange) Commit(ctx context.Context) error {
	c, bg := e.c, context.Background()
	var firstErr error
	for _, a := range e.accounts {
		if e.previous[a.ID] == e.target() {
			continue
		}
		if firstErr != nil {
			e.restore(a)
			continue
		}
		if firstErr = c.migrateDatabases(ctx, a, e.enabled); firstErr != nil {
			if mode, ok, _ := detectDiskDatabaseMode(a.Dirs); ok {
				c.warn(c.db.SetDatabaseMode(bg, a.ID, string(mode)))
			}
			continue
		}
		firstErr = c.db.SetDatabaseMode(bg, a.ID, string(e.target()))
	}
	if firstErr != nil {
		return firstErr
	}
	return c.SetEncryptionDefault(bg, e.enabled)
}
