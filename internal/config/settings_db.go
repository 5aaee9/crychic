// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"

	"crychic/internal/dbguard"
)

// settingsDBFile is the settings database in the data directory.
const settingsDBFile = "settings.db"

// GlobalScope is the scope of the device's own settings; an account's
// settings are in the scope named by its account ID.
const GlobalScope = ""

var settingsUpgradeV1 = dbutil.WrapUpgrade(0, 1, 1, "Create settings tables", dbutil.TxnModeOn, func(ctx context.Context, db *dbutil.Database) error {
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
})

var settingsUpgrades = dbutil.BuildUpgradeTable().
	With(settingsUpgradeV1).
	With(dbutil.WrapUpgrade(1, 2, 2, "Store map settings per entry", dbutil.TxnModeOn, upgradeSettingsV2)).
	With(dbutil.WrapUpgrade(2, 3, 3, "Store account registry in settings database", dbutil.TxnModeOn, upgradeSettingsV3)).
	With(dbutil.WrapUpgrade(3, 4, 4, "Store app build high-water mark", dbutil.TxnModeOn, upgradeSettingsV4)).
	With(dbutil.WrapUpgrade(4, 5, 5, "Store camera and screen sharing preferences", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
	With(dbutil.WrapUpgrade(5, 6, 6, "Track per-account database encryption", dbutil.TxnModeOn, upgradeSettingsV6)).
	With(dbutil.WrapUpgrade(6, 7, 7, "Track device database encryption", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
	With(dbutil.WrapUpgrade(7, 8, 8, "Store passphrase vault and wrapped account keys", dbutil.TxnModeOn, upgradeSettingsV8)).
	With(dbutil.WrapUpgrade(8, 9, 9, "Store voice message transcription preferences", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
	With(dbutil.WrapUpgrade(9, 10, 10, "Store outgoing voice transcription preferences", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
	With(dbutil.WrapUpgrade(10, 11, 11, "Store per-account push subscription receipts", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
	Finish()

func upgradeSettingsV6(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `CREATE TABLE IF NOT EXISTS database_encryption (scope TEXT PRIMARY KEY, mode TEXT NOT NULL CHECK(mode IN ('plain','encrypted','enable','disable')))`)
	return err
}

// Keep the migration journal separate from resettable preferences.
func (d *SettingsDB) DatabaseMode(ctx context.Context, scope string) (string, error) {
	if d == nil {
		return "plain", nil
	}
	var mode string
	err := d.db.QueryRow(ctx, "SELECT mode FROM database_encryption WHERE scope=$1", scope).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "plain", nil
	}
	return mode, err
}

func (s *AccountPrefsStore) DatabaseMode(ctx context.Context) (string, error) {
	return s.db.DatabaseMode(ctx, s.scope)
}

func (s *AccountPrefsStore) SetDatabaseMode(ctx context.Context, mode string) error {
	if s.scope == GlobalScope {
		return errors.New("missing account database")
	}
	return s.db.SetDatabaseMode(ctx, s.scope, mode)
}

func (d *SettingsDB) DatabaseEncryptionEnabled(ctx context.Context) (bool, error) {
	mode, err := d.DatabaseMode(ctx, GlobalScope)
	return mode == "encrypted", err
}

func (d *SettingsDB) SetDatabaseEncryptionEnabled(ctx context.Context, enabled bool) error {
	mode := "plain"
	if enabled {
		mode = "encrypted"
	}
	return d.SetDatabaseMode(ctx, GlobalScope, mode)
}

func (d *SettingsDB) PendingDatabaseMigration(ctx context.Context) (string, error) {
	if d == nil {
		return "", nil
	}
	var mode string
	err := d.db.QueryRow(ctx, "SELECT mode FROM database_encryption WHERE scope != '' AND mode IN ('enable','disable') LIMIT 1").Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return mode, err
}

func (d *SettingsDB) SetDatabaseMode(ctx context.Context, scope, mode string) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	_, err := d.db.Exec(ctx, "INSERT INTO database_encryption(scope,mode) VALUES ($1,$2) ON CONFLICT(scope) DO UPDATE SET mode=excluded.mode", scope, mode)
	return err
}

// SetDatabaseModes sets the mode of every given scope, or of none.
func (d *SettingsDB) SetDatabaseModes(ctx context.Context, modes map[string]string) error {
	if d == nil {
		return errors.New("missing settings db")
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		for scope, mode := range modes {
			if err := d.SetDatabaseMode(ctx, scope, mode); err != nil {
				return err
			}
		}
		return nil
	})
}

func upgradeSettingsV4(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `
		CREATE TABLE app_state (
			id         INTEGER PRIMARY KEY CHECK (id = 1),
			min_build  TEXT NOT NULL DEFAULT '',
			version    TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL DEFAULT 0
		);
	`)
	return err
}

func upgradeSettingsV3(ctx context.Context, db *dbutil.Database) error {
	_, err := db.Exec(ctx, `
		CREATE TABLE account_registry_meta (
			id                INTEGER PRIMARY KEY CHECK (id = 1),
			active_account_id TEXT NOT NULL DEFAULT '',
			initialized       INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE account_registry (
			id             TEXT PRIMARY KEY,
			position       INTEGER NOT NULL,
			is_guest       INTEGER NOT NULL DEFAULT 0,
			user_id        TEXT NOT NULL DEFAULT '',
			homeserver_url TEXT NOT NULL DEFAULT '',
			display_name   TEXT NOT NULL DEFAULT '',
			avatar_mxc     TEXT NOT NULL DEFAULT '',
			migrate_prefs  INTEGER NOT NULL DEFAULT 0
		);
	`)
	return err
}

func upgradeSettingsV2(ctx context.Context, db *dbutil.Database) error {
	if _, err := db.Exec(ctx, `
		CREATE TABLE setting_entry (
			scope TEXT NOT NULL,
			key   TEXT NOT NULL,
			entry TEXT NOT NULL,
			value TEXT NOT NULL,
			PRIMARY KEY (scope, key, entry)
		);
	`); err != nil {
		return err
	}
	rows, err := db.Query(ctx, `
		SELECT scope, key, value FROM setting
		WHERE key IN ('notifications.rooms', 'translation.rooms', 'state.sidebar.sections', 'state.call_peers')
	`)
	if err != nil {
		return err
	}
	type oldRow struct{ scope, key, value string }
	var old []oldRow
	for rows.Next() {
		var r oldRow
		if err := rows.Scan(&r.scope, &r.key, &r.value); err != nil {
			rows.Close()
			return err
		}
		old = append(old, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range old {
		var entries map[string]jsontext.Value
		if err := json.Unmarshal([]byte(r.value), &entries); err != nil || entries == nil {
			continue
		}
		for entry, value := range entries {
			if _, err := db.Exec(ctx, `INSERT INTO setting_entry (scope, key, entry, value) VALUES ($1, $2, $3, $4)
				ON CONFLICT (scope, key, entry) DO UPDATE SET value = excluded.value`, r.scope, r.key, entry, string(value)); err != nil {
				return err
			}
		}
		if _, err := db.Exec(ctx, `DELETE FROM setting WHERE scope = $1 AND key = $2`, r.scope, r.key); err != nil {
			return err
		}
	}
	return nil
}

// SettingsDB keeps the settings that differ from their defaults, for this
// device and for each account.
type SettingsDB struct {
	db *dbutil.Database
}

// CheckSettingsDBFile verifies that settings.db in dir is not newer than this build supports.
func CheckSettingsDBFile(ctx context.Context, dir string) error {
	if dir == "" {
		return nil
	}
	return dbguard.CheckFile(ctx, filepath.Join(dir, settingsDBFile), dbguard.TableCheck{Table: "version", MaxSupported: len(settingsUpgrades)})
}

// CheckSettingsDBCurrent is CheckSettingsDBFile for a caller that must not
// change settings.db: it also refuses one that is missing, or that waits for
// an upgrade, with dbguard.ErrUpgradePending.
func CheckSettingsDBCurrent(ctx context.Context, dir string) error {
	path := filepath.Join(dir, settingsDBFile)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: no %s yet", dbguard.ErrUpgradePending, path)
	}
	return dbguard.CheckFileCurrent(ctx, path, nil, dbguard.TableCheck{Table: "version", MaxSupported: len(settingsUpgrades)})
}

// OpenSettingsDB opens or creates settings.db in dir.
func OpenSettingsDB(dir string) (*SettingsDB, error) {
	if dir == "" {
		return nil, errors.New("the system gives the app no directory for its files")
	}
	ctx := context.Background()
	path := filepath.Join(dir, settingsDBFile)
	if err := dbguard.CheckFile(ctx, path, dbguard.TableCheck{Table: "version", MaxSupported: len(settingsUpgrades)}); err != nil {
		return nil, err
	}
	dsn := dbguard.FileURI(path, "_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=journal_mode(WAL)")
	raw, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open settings db: %w", err)
	}
	if err := dbguard.CheckDB(ctx, raw, path, dbguard.TableCheck{Table: "version", MaxSupported: len(settingsUpgrades)}); err != nil {
		_ = raw.Close()
		return nil, err
	}
	db, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("open settings db: %w", err)
	}
	db.UpgradeTable = settingsUpgrades
	if err := db.Upgrade(ctx); err != nil {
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

// Entries reads the stored per-entry values of scope by setting key and entry key.
func (d *SettingsDB) Entries(ctx context.Context, scope string) (map[string]map[string]jsontext.Value, error) {
	rows, err := d.db.Query(ctx, `SELECT key, entry, value FROM setting_entry WHERE scope = $1`, scope)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]jsontext.Value{}
	for rows.Next() {
		var key, entry, value string
		if err := rows.Scan(&key, &entry, &value); err != nil {
			return nil, err
		}
		if out[key] == nil {
			out[key] = map[string]jsontext.Value{}
		}
		out[key][entry] = jsontext.Value(value)
	}
	return out, rows.Err()
}

// Write stores the values in changes for scope; a nil value deletes the key,
// which then takes its default.
func (d *SettingsDB) Write(ctx context.Context, scope string, changes map[string]jsontext.Value) error {
	return d.WriteBatch(ctx, scope, changes, nil)
}

// WriteEntries stores the per-entry values in changes for scope; a nil value
// deletes that entry.
func (d *SettingsDB) WriteEntries(ctx context.Context, scope string, changes map[string]map[string]jsontext.Value) error {
	return d.WriteBatch(ctx, scope, nil, changes)
}

// WriteBatch stores scalar and per-entry changes for scope in one transaction.
func (d *SettingsDB) WriteBatch(ctx context.Context, scope string, rows map[string]jsontext.Value, entries map[string]map[string]jsontext.Value) error {
	if len(rows) == 0 && len(entries) == 0 {
		return nil
	}
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := d.writeTx(ctx, scope, rows); err != nil {
			return err
		}
		return d.writeEntriesTx(ctx, scope, entries)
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

func (d *SettingsDB) writeEntriesTx(ctx context.Context, scope string, changes map[string]map[string]jsontext.Value) error {
	for key, entries := range changes {
		for entry, value := range entries {
			var err error
			if value == nil {
				_, err = d.db.Exec(ctx, `DELETE FROM setting_entry WHERE scope = $1 AND key = $2 AND entry = $3`, scope, key, entry)
			} else {
				_, err = d.db.Exec(ctx, `INSERT INTO setting_entry (scope, key, entry, value) VALUES ($1, $2, $3, $4)
					ON CONFLICT (scope, key, entry) DO UPDATE SET value = excluded.value`, scope, key, entry, string(value))
			}
			if err != nil {
				return err
			}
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

// Import stores rows and entries for scope and records that scope no longer
// reads its older preferences file, at once.
func (d *SettingsDB) Import(ctx context.Context, scope string, rows map[string]jsontext.Value, entries map[string]map[string]jsontext.Value) error {
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := d.writeTx(ctx, scope, rows); err != nil {
			return err
		}
		if err := d.writeEntriesTx(ctx, scope, entries); err != nil {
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
		if _, err := d.db.Exec(ctx, "DELETE FROM database_encryption WHERE scope=$1", scope); err != nil {
			return err
		}
		if _, err := d.db.Exec(ctx, "DELETE FROM account_key_wrap WHERE scope=$1", scope); err != nil {
			return err
		}
		if _, err := d.db.Exec(ctx, `DELETE FROM setting WHERE scope = $1`, scope); err != nil {
			return err
		}
		if _, err := d.db.Exec(ctx, `DELETE FROM setting_entry WHERE scope = $1`, scope); err != nil {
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
	rows, err := d.db.Query(ctx, `SELECT scope FROM database_encryption UNION SELECT scope FROM account_key_wrap UNION SELECT scope FROM setting_import UNION SELECT scope FROM setting UNION SELECT scope FROM setting_entry`)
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

// AccountRegistry reads the stored account registry from settings.db.
// found is false until a registry has been saved or imported.
func (d *SettingsDB) AccountRegistry(ctx context.Context) (reg AccountRegistry, found bool, err error) {
	if d == nil {
		return AccountRegistry{Version: accountRegistryVersion}, false, nil
	}
	var active string
	var initialized int
	err = d.db.QueryRow(ctx, `SELECT active_account_id, initialized FROM account_registry_meta WHERE id = 1`).Scan(&active, &initialized)
	if errors.Is(err, sql.ErrNoRows) {
		return AccountRegistry{Version: accountRegistryVersion}, false, nil
	}
	if err != nil {
		return AccountRegistry{}, false, err
	}
	if initialized == 0 {
		return AccountRegistry{Version: accountRegistryVersion}, false, nil
	}
	rows, err := d.db.Query(ctx, `
		SELECT id, is_guest, user_id, homeserver_url, display_name, avatar_mxc, migrate_prefs
		FROM account_registry ORDER BY position ASC
	`)
	if err != nil {
		return AccountRegistry{}, false, err
	}
	defer rows.Close()
	reg = AccountRegistry{Version: accountRegistryVersion, ActiveAccountID: active}
	for rows.Next() {
		var e AccountEntry
		var isGuest, migratePrefs int
		if err := rows.Scan(&e.ID, &isGuest, &e.UserID, &e.HomeserverURL, &e.DisplayName, &e.AvatarMXC, &migratePrefs); err != nil {
			return AccountRegistry{}, false, err
		}
		e.IsGuest = isGuest != 0
		e.MigratePrefs = migratePrefs != 0
		reg.Accounts = append(reg.Accounts, e)
	}
	if err := rows.Err(); err != nil {
		return AccountRegistry{}, false, err
	}
	reg.Normalize()
	return reg, true, nil
}

// SaveAccountRegistry replaces the stored account registry in settings.db.
func (d *SettingsDB) SaveAccountRegistry(ctx context.Context, reg AccountRegistry) error {
	if d == nil {
		return nil
	}
	reg.Normalize()
	return d.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if _, err := d.db.Exec(ctx, `
			INSERT INTO account_registry_meta (id, active_account_id, initialized) VALUES (1, $1, 1)
			ON CONFLICT (id) DO UPDATE SET active_account_id = excluded.active_account_id, initialized = 1
		`, reg.ActiveAccountID); err != nil {
			return err
		}
		if _, err := d.db.Exec(ctx, `DELETE FROM account_registry`); err != nil {
			return err
		}
		for i, e := range reg.Accounts {
			isGuest := 0
			if e.IsGuest {
				isGuest = 1
			}
			migratePrefs := 0
			if e.MigratePrefs {
				migratePrefs = 1
			}
			if _, err := d.db.Exec(ctx, `
				INSERT INTO account_registry (id, position, is_guest, user_id, homeserver_url, display_name, avatar_mxc, migrate_prefs)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			`, e.ID, i, isGuest, e.UserID, e.HomeserverURL, e.DisplayName, e.AvatarMXC, migratePrefs); err != nil {
				return err
			}
		}
		return nil
	})
}
