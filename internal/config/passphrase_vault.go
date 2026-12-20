// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"go.mau.fi/util/dbutil"

	"crychic/internal/keywrap"
)

func upgradeSettingsV8(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `
		CREATE TABLE passphrase_vault (
			id          INTEGER PRIMARY KEY CHECK (id = 1),
			algorithm   TEXT NOT NULL,
			salt        BLOB NOT NULL,
			time        INTEGER NOT NULL,
			memory_kib  INTEGER NOT NULL,
			threads     INTEGER NOT NULL,
			wrapped_key BLOB NOT NULL,
			version     INTEGER NOT NULL
		);
		CREATE TABLE account_key_wrap (
			scope       TEXT PRIMARY KEY,
			wrapped_key BLOB NOT NULL
		);
	`)
	return err
}

func validateVault(v keywrap.Vault) error {
	if err := v.Params.Validate(); err != nil {
		return err
	}
	if err := v.CheckVersion(); err != nil {
		return err
	}
	if len(v.WrappedKey) == 0 {
		return errors.New("wrapped vault key is empty")
	}
	return nil
}

// HasPassphraseVault reports whether a passphrase vault is configured.
func (d *SettingsDB) HasPassphraseVault(ctx context.Context) (bool, error) {
	if d == nil {
		return false, nil
	}
	var exists bool
	err := d.db.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM passphrase_vault WHERE id = 1)").Scan(&exists)
	return exists, err
}

// PassphraseVault reads the configured passphrase vault, if any.
func (d *SettingsDB) PassphraseVault(ctx context.Context) (keywrap.Vault, bool, error) {
	if d == nil {
		return keywrap.Vault{}, false, nil
	}
	var (
		v       keywrap.Vault
		t       int64
		memKiB  int64
		threads int64
		version int64
	)
	err := d.db.QueryRow(ctx, `
		SELECT algorithm, salt, time, memory_kib, threads, wrapped_key, version
		FROM passphrase_vault WHERE id = 1
	`).Scan(&v.Params.Algorithm, &v.Params.Salt, &t, &memKiB, &threads, &v.WrappedKey, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return keywrap.Vault{}, false, nil
	}
	if err != nil {
		return keywrap.Vault{}, false, err
	}
	if t < 0 || memKiB < 0 || threads < 0 || t > int64(^uint32(0)) || memKiB > int64(^uint32(0)) || threads > int64(^uint8(0)) || version < 0 || version > int64(^uint32(0)) {
		return keywrap.Vault{}, false, keywrap.ErrInvalidParams
	}
	v.Version = uint32(version)
	v.Params.Time = uint32(t)
	v.Params.MemoryKiB = uint32(memKiB)
	v.Params.Threads = uint8(threads)
	if err := validateVault(v); err != nil {
		return keywrap.Vault{}, false, fmt.Errorf("stored passphrase vault: %w", err)
	}
	return v, true, nil
}

// SetPassphraseVault replaces the stored passphrase vault entry without touching wrapped account keys.
func (d *SettingsDB) SetPassphraseVault(ctx context.Context, v keywrap.Vault) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	if err := validateVault(v); err != nil {
		return err
	}
	_, err := d.db.Exec(ctx, `
		INSERT INTO passphrase_vault (id, algorithm, salt, time, memory_kib, threads, wrapped_key, version)
		VALUES (1, $1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT(id) DO UPDATE SET
			algorithm = excluded.algorithm,
			salt = excluded.salt,
			time = excluded.time,
			memory_kib = excluded.memory_kib,
			threads = excluded.threads,
			wrapped_key = excluded.wrapped_key,
			version = excluded.version
	`, v.Params.Algorithm, v.Params.Salt, int64(v.Params.Time), int64(v.Params.MemoryKiB), int64(v.Params.Threads), v.WrappedKey, int64(v.Version))
	return err
}

// EnablePassphraseVault atomically stores the vault and all wrapped account root keys.
func (d *SettingsDB) EnablePassphraseVault(ctx context.Context, v keywrap.Vault, wraps map[string][]byte) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	if err := validateVault(v); err != nil {
		return err
	}
	for scope, wrapped := range wraps {
		if scope == GlobalScope {
			return errors.New("missing account scope for wrapped key")
		}
		if len(wrapped) == 0 {
			return fmt.Errorf("wrapped key for account %q is empty", scope)
		}
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := d.SetPassphraseVault(ctx, v); err != nil {
			return err
		}
		if _, err := d.db.Exec(ctx, "DELETE FROM account_key_wrap"); err != nil {
			return err
		}
		for scope, wrapped := range wraps {
			if _, err := d.db.Exec(ctx, "INSERT INTO account_key_wrap (scope, wrapped_key) VALUES ($1, $2)", scope, wrapped); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClearPassphraseVault atomically removes the passphrase vault and all wrapped account keys.
func (d *SettingsDB) ClearPassphraseVault(ctx context.Context) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	return d.db.DoTxn(ctx, nil, d.clearPassphraseVault)
}

// ClearPassphraseVaultInTxn removes the vault and its wrapped keys as part of the
// caller's transaction, so a vault cleanup cannot half-commit with the change that
// made it necessary.
func (d *SettingsDB) ClearPassphraseVaultInTxn(ctx context.Context, fn func(context.Context) error) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := fn(ctx); err != nil {
			return err
		}
		return d.clearPassphraseVault(ctx)
	})
}

func (d *SettingsDB) clearPassphraseVault(ctx context.Context) error {
	if _, err := d.db.Exec(ctx, "DELETE FROM account_key_wrap"); err != nil {
		return err
	}
	_, err := d.db.Exec(ctx, "DELETE FROM passphrase_vault")
	return err
}

// AccountKeyWrap reads the wrapped root key for scope.
func (d *SettingsDB) AccountKeyWrap(ctx context.Context, scope string) ([]byte, bool, error) {
	if d == nil {
		return nil, false, nil
	}
	var wrapped []byte
	err := d.db.QueryRow(ctx, "SELECT wrapped_key FROM account_key_wrap WHERE scope = $1", scope).Scan(&wrapped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return wrapped, true, nil
}

// AccountKeyWraps returns every stored wrapped account root key keyed by scope.
func (d *SettingsDB) AccountKeyWraps(ctx context.Context) (map[string][]byte, error) {
	if d == nil {
		return nil, nil
	}
	rows, err := d.db.Query(ctx, "SELECT scope, wrapped_key FROM account_key_wrap")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var scope string
		var wrapped []byte
		if err := rows.Scan(&scope, &wrapped); err != nil {
			return nil, err
		}
		out[scope] = wrapped
	}
	return out, rows.Err()
}

// SetAccountKeyWrap stores or updates the wrapped root key for scope.
func (d *SettingsDB) SetAccountKeyWrap(ctx context.Context, scope string, wrapped []byte) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	if scope == GlobalScope {
		return errors.New("missing account scope for wrapped key")
	}
	if len(wrapped) == 0 {
		return errors.New("wrapped key is empty")
	}
	_, err := d.db.Exec(ctx, `
		INSERT INTO account_key_wrap (scope, wrapped_key) VALUES ($1, $2)
		ON CONFLICT(scope) DO UPDATE SET wrapped_key = excluded.wrapped_key
	`, scope, wrapped)
	return err
}

// DeleteAccountKeyWrap removes the wrapped root key for scope.
func (d *SettingsDB) DeleteAccountKeyWrap(ctx context.Context, scope string) error {
	if d == nil {
		return nil
	}
	_, err := d.db.Exec(ctx, "DELETE FROM account_key_wrap WHERE scope = $1", scope)
	return err
}
