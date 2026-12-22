// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"context"

	"crychic/internal/config"
)

// EncryptionChange is a recorded intent to convert the databases of accounts.
type EncryptionChange struct {
	c        *Custodian
	accounts []Account
	// previous holds the modes to go back to, by settings scope.
	previous map[string]string
	enabled  bool
}

// SetEncryptionDefault sets the mode new accounts start in.
func (c *Custodian) SetEncryptionDefault(ctx context.Context, enabled bool) error {
	return c.db.SetDatabaseEncryptionEnabled(ctx, enabled)
}

// PrepareEncryption proves that every key the change needs loads, then sets the
// default for new accounts and marks the accounts to convert as pending, all at
// once. A pending account is finished by PrepareDatabases if the change never
// commits, so the default has to match by then.
func (c *Custodian) PrepareEncryption(ctx context.Context, accounts []Account, enabled bool) (*EncryptionChange, error) {
	e := &EncryptionChange{c: c, accounts: accounts, previous: make(map[string]string, len(accounts)+1), enabled: enabled}
	pending := DatabaseDisablePending
	if enabled {
		pending = DatabaseEnablePending
	}
	fallback, err := c.db.DatabaseMode(ctx, config.GlobalScope)
	if err != nil {
		return nil, err
	}
	e.previous[config.GlobalScope] = fallback
	next := map[string]string{config.GlobalScope: string(e.target())}
	for _, a := range accounts {
		raw, err := c.db.DatabaseMode(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		mode := DatabaseMode(raw)
		if enabled || mode == DatabaseEncrypted || mode == DatabaseDisablePending {
			keys, err := c.derivedKeys(ctx, a)
			if err != nil {
				return nil, err
			}
			keys.Clear()
		}
		if mode != e.target() {
			e.previous[a.ID] = raw
			next[a.ID] = string(pending)
		}
	}
	if err := c.db.SetDatabaseModes(ctx, next); err != nil {
		return nil, err
	}
	return e, nil
}

func (e *EncryptionChange) target() DatabaseMode {
	if e.enabled {
		return DatabaseEncrypted
	}
	return DatabasePlain
}

// Rollback gives every account and the default their previous mode back.
func (e *EncryptionChange) Rollback() {
	e.c.warn(e.c.db.SetDatabaseModes(context.Background(), e.previous))
}

// Commit converts the databases. After a failure the remaining accounts and the
// default get their previous mode back. Call it with every session closed.
func (e *EncryptionChange) Commit(ctx context.Context) error {
	c, bg := e.c, context.Background()
	for _, a := range e.accounts {
		if _, converts := e.previous[a.ID]; !converts {
			continue
		}
		if err := c.migrateDatabases(ctx, a, e.enabled); err != nil {
			delete(e.previous, a.ID)
			if mode, ok, _ := detectDiskDatabaseMode(a.Dirs); ok {
				e.previous[a.ID] = string(mode)
			}
			e.Rollback()
			return err
		}
		delete(e.previous, a.ID)
		if err := c.db.SetDatabaseMode(bg, a.ID, string(e.target())); err != nil {
			e.Rollback()
			return err
		}
	}
	return nil
}
