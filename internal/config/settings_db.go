// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
)

// settingsDBFile is the settings database in the data directory.
const settingsDBFile = "settings.db"

// GlobalScope is the scope of the device's own settings; an account's
// settings are in the scope named by its account ID.
const GlobalScope = ""

var settingsUpgrades = dbutil.BuildUpgradeTable().
	With(dbutil.WrapUpgrade(0, 1, 1, "Create settings tables", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
		_, err := db.Exec(ctx, `
			CREATE TABLE setting (
				scope TEXT NOT NULL,
				key   TEXT NOT NULL,
				value TEXT NOT NULL,
				PRIMARY KEY (scope, key)
			);
			CREATE TABLE setting_import (
				scope       TEXT PRIMARY KEY,
				imported_at INTEGER NOT NULL
			);
		`)
		return err
	})).
	Finish()

// SettingsDB keeps the settings that differ from their defaults, for this
// device and for each account.
type SettingsDB struct {
	db *dbutil.Database
}

// OpenSettingsDB opens or creates settings.db in dir.
func OpenSettingsDB(dir string) (*SettingsDB, error) {
	if dir == "" {
		return nil, errors.New("the system gives the app no directory for its files")
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=journal_mode(WAL)", filepath.Join(dir, settingsDBFile))
	raw, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open settings db: %w", err)
	}
	db, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("open settings db: %w", err)
	}
	db.UpgradeTable = settingsUpgrades
	if err := db.Upgrade(context.Background()); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("upgrade settings db: %w", err)
	}
	return &SettingsDB{db: db}, nil
}

// Close closes the database.
func (d *SettingsDB) Close() error {
	if d == nil {
		return nil
	}
	return d.db.Close()
}

// Rows reads the stored values of scope by key.
func (d *SettingsDB) Rows(ctx context.Context, scope string) (map[string]jsontext.Value, error) {
	rows, err := d.db.Query(ctx, `SELECT key, value FROM setting WHERE scope = $1`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]jsontext.Value{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		out[key] = jsontext.Value(value)
	}
	return out, rows.Err()
}

// Write stores the values in changes for scope; a nil value deletes the key,
// which then takes its default.
func (d *SettingsDB) Write(ctx context.Context, scope string, changes map[string]jsontext.Value) error {
	if len(changes) == 0 {
		return nil
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		return d.writeTx(ctx, scope, changes)
	})
}

func (d *SettingsDB) writeTx(ctx context.Context, scope string, changes map[string]jsontext.Value) error {
	for key, value := range changes {
		var err error
		if value == nil {
			_, err = d.db.Exec(ctx, `DELETE FROM setting WHERE scope = $1 AND key = $2`, scope, key)
		} else {
			_, err = d.db.Exec(ctx, `INSERT INTO setting (scope, key, value) VALUES ($1, $2, $3)
				ON CONFLICT (scope, key) DO UPDATE SET value = excluded.value`, scope, key, string(value))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Imported reports whether the older preferences file of scope was already
// read into the database, or scope started in the database.
func (d *SettingsDB) Imported(ctx context.Context, scope string) (bool, error) {
	var at int64
	err := d.db.QueryRow(ctx, `SELECT imported_at FROM setting_import WHERE scope = $1`, scope).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Import stores rows for scope and records that scope no longer reads its
// older preferences file, at once.
func (d *SettingsDB) Import(ctx context.Context, scope string, rows map[string]jsontext.Value) error {
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := d.writeTx(ctx, scope, rows); err != nil {
			return err
		}
		_, err := d.db.Exec(ctx, `INSERT INTO setting_import (scope, imported_at) VALUES ($1, $2)
			ON CONFLICT (scope) DO NOTHING`, scope, time.Now().UnixMilli())
		return err
	})
}

// DeleteScope forgets every setting of scope, as when its account is removed.
func (d *SettingsDB) DeleteScope(ctx context.Context, scope string) error {
	if d == nil {
		return nil
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if _, err := d.db.Exec(ctx, `DELETE FROM setting WHERE scope = $1`, scope); err != nil {
			return err
		}
		_, err := d.db.Exec(ctx, `DELETE FROM setting_import WHERE scope = $1`, scope)
		return err
	})
}

// DeleteOtherAccounts forgets the settings of every account not in keep.
func (d *SettingsDB) DeleteOtherAccounts(ctx context.Context, keep []string) error {
	if d == nil {
		return nil
	}
	scopes := map[string]bool{GlobalScope: true}
	for _, id := range keep {
		scopes[id] = true
	}
	rows, err := d.db.Query(ctx, `SELECT scope FROM setting_import UNION SELECT scope FROM setting`)
	if err != nil {
		return err
	}
	var drop []string
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			rows.Close()
			return err
		}
		if !scopes[scope] {
			drop = append(drop, scope)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var errs []error
	for _, scope := range drop {
		errs = append(errs, d.DeleteScope(ctx, scope))
	}
	return errors.Join(errs...)
}
