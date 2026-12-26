// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package dbguard rejects SQLite databases whose schema version is newer than
// this build supports, before any migration or write runs.
package dbguard

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"
)

// ErrDatabaseDowngrade reports that a database on disk has a schema version
// newer than this build supports.
var ErrDatabaseDowngrade = errors.New("database schema version is newer than this build supports")

// ErrUpgradePending reports that a database on disk has a schema version
// older than this build's, which opening it would upgrade.
var ErrUpgradePending = errors.New("database schema waits for an upgrade")

// DowngradeError describes a database created or upgraded by a newer build.
type DowngradeError struct {
	Path         string
	Table        string
	Stored       int
	MaxSupported int
}

func (e *DowngradeError) Error() string {
	return fmt.Sprintf("%s: %s (%s) is at v%d, this build supports up to v%d",
		ErrDatabaseDowngrade, e.Path, e.Table, e.Stored, e.MaxSupported)
}

func (e *DowngradeError) Unwrap() error {
	return ErrDatabaseDowngrade
}

// TableCheck declares the highest schema version supported for one dbutil
// version table.
type TableCheck struct {
	Table        string
	MaxSupported int
}

var uriPathEscaper = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// FileURI formats a filesystem path as a SQLite file: URI with path
// characters that delimit URI queries or fragments properly escaped.
func FileURI(path, query string) string {
	escaped := uriPathEscaper.Replace(filepath.ToSlash(path))
	if query == "" {
		return "file:" + escaped
	}
	return "file:" + escaped + "?" + query
}

func readOnlyDSN(path string) string {
	return FileURI(path, "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)")
}

func validTableName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

// CheckFile inspects path in read-only mode and returns *DowngradeError if any
// version table listed in checks is newer than supported. Missing or empty
// files are accepted without creating anything on disk.
func CheckFile(ctx context.Context, path string, checks ...TableCheck) error {
	return CheckFileWithKey(ctx, path, nil, checks...)
}

func CheckFileWithKey(ctx context.Context, path string, key []byte, checks ...TableCheck) error {
	return checkFile(ctx, path, key, checks, false)
}

// CheckFileCurrent is CheckFileWithKey for a caller that must leave upgrades
// to someone else: it also returns ErrUpgradePending if a version table listed
// in checks is older than this build's.
func CheckFileCurrent(ctx context.Context, path string, key []byte, checks ...TableCheck) error {
	return checkFile(ctx, path, key, checks, true)
}

func checkFile(ctx context.Context, path string, key []byte, checks []TableCheck, current bool) error {
	if path == "" || len(checks) == 0 {
		return nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return nil
	}
	var db *sql.DB
	if key == nil {
		db, err = sqlite.Open(readOnlyDSN(path))
	} else {
		db, err = sqlite.OpenEncrypted(readOnlyDSN(path), key)
	}
	if err != nil {
		return fmt.Errorf("inspect database %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	return checkVersions(ctx, db, path, checks, current)
}

// CheckDB runs read-only version checks against an open SQLite database before
// any migration runs. It checks the recorded version directly and ignores
// dbutil's compat column so schema downgrades are never allowed.
func CheckDB(ctx context.Context, db *sql.DB, path string, checks ...TableCheck) error {
	return checkVersions(ctx, db, path, checks, false)
}

func checkVersions(ctx context.Context, db *sql.DB, path string, checks []TableCheck, current bool) error {
	if db == nil || len(checks) == 0 {
		return nil
	}
	for _, c := range checks {
		if !validTableName(c.Table) {
			return fmt.Errorf("invalid version table name %q", c.Table)
		}
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND tbl_name=?1)", c.Table).Scan(&exists); err != nil {
			return fmt.Errorf("check version table %s in %s: %w", c.Table, path, err)
		}
		if !exists {
			continue
		}
		var stored sql.NullInt64
		if err := db.QueryRowContext(ctx, fmt.Sprintf(`SELECT MAX(version) FROM "%s"`, c.Table)).Scan(&stored); err != nil {
			return fmt.Errorf("read version table %s in %s: %w", c.Table, path, err)
		}
		if stored.Valid && int(stored.Int64) > c.MaxSupported {
			return &DowngradeError{
				Path:         path,
				Table:        c.Table,
				Stored:       int(stored.Int64),
				MaxSupported: c.MaxSupported,
			}
		}
		if current && stored.Valid && int(stored.Int64) < c.MaxSupported {
			return fmt.Errorf("%w: %s (%s) is at v%d, this build uses v%d", ErrUpgradePending, path, c.Table, stored.Int64, c.MaxSupported)
		}
	}
	return nil
}

// AssertStrictCompat verifies in tests that every registered step in table sets
// compat == upgradesTo so older builds can never open an upgraded database.
func AssertStrictCompat(t testing.TB, table dbutil.UpgradeTable) {
	t.Helper()
	if len(table) == 0 {
		t.Fatal("upgrade table is empty")
	}
	for i, step := range table {
		v := reflect.ValueOf(step)
		if v.FieldByName("fn").IsNil() {
			continue
		}
		to := int(v.FieldByName("upgradesTo").Int())
		compat := int(v.FieldByName("compatVersion").Int())
		msg := v.FieldByName("message").String()
		if compat != to {
			t.Errorf("upgrade[%d] (%q): compat = %d, want %d (compat must equal version)", i, msg, compat, to)
		}
	}
}
