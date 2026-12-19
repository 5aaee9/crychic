// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package dbguard_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/liustack/sqlite"
	"go.mau.fi/util/dbutil"

	"crychic/internal/dbguard"
)

func TestCheckFileMissingAndEmpty(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.db")
	if err := dbguard.CheckFile(t.Context(), missing, dbguard.TableCheck{Table: "version", MaxSupported: 1}); err != nil {
		t.Fatalf("missing file returned error: %v", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckFile created missing file: %v", err)
	}

	empty := filepath.Join(dir, "empty.db")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := dbguard.CheckFile(t.Context(), empty, dbguard.TableCheck{Table: "version", MaxSupported: 1}); err != nil {
		t.Fatalf("empty file returned error: %v", err)
	}
}

func TestCheckFileRejectsNewerVersionEvenWithLowCompat(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "future.db")
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path) + "?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	const sqlSeed = `
		CREATE TABLE version (version INTEGER, compat INTEGER);
		INSERT INTO version (version, compat) VALUES (5, 1);
		CREATE TABLE crypto_version (version INTEGER, compat INTEGER);
		INSERT INTO crypto_version (version, compat) VALUES (30, 10);
	`
	if _, err := raw.ExecContext(t.Context(), sqlSeed); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	// Keep the writer open so WAL frames are active during read-only inspection.
	defer func() { _ = raw.Close() }()

	err = dbguard.CheckFile(t.Context(), path,
		dbguard.TableCheck{Table: "version", MaxSupported: 4},
		dbguard.TableCheck{Table: "crypto_version", MaxSupported: 30},
	)
	var dg *dbguard.DowngradeError
	if !errors.Is(err, dbguard.ErrDatabaseDowngrade) || !errors.As(err, &dg) {
		t.Fatalf("err = %v, want DowngradeError", err)
	}
	if dg.Path != path || dg.Table != "version" || dg.Stored != 5 || dg.MaxSupported != 4 {
		t.Fatalf("unexpected DowngradeError: %+v", dg)
	}

	err = dbguard.CheckFile(t.Context(), path,
		dbguard.TableCheck{Table: "version", MaxSupported: 5},
		dbguard.TableCheck{Table: "crypto_version", MaxSupported: 23},
	)
	if !errors.As(err, &dg) || dg.Table != "crypto_version" || dg.Stored != 30 || dg.MaxSupported != 23 {
		t.Fatalf("crypto check err = %v, dg = %+v", err, dg)
	}

	if err := dbguard.CheckFile(t.Context(), path,
		dbguard.TableCheck{Table: "version", MaxSupported: 5},
		dbguard.TableCheck{Table: "crypto_version", MaxSupported: 30},
	); err != nil {
		t.Fatalf("supported versions rejected: %v", err)
	}
}

func TestCheckFileDoesNotModifyDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "readonly.db")
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	const sqlSeed = `
		CREATE TABLE version (version INTEGER, compat INTEGER);
		INSERT INTO version (version, compat) VALUES (9, 9);
	`
	if _, err := raw.ExecContext(t.Context(), sqlSeed); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = dbguard.CheckFile(t.Context(), path, dbguard.TableCheck{Table: "version", MaxSupported: 3})
	if !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("err = %v, want ErrDatabaseDowngrade", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("CheckFile modified the database file")
	}
}

func TestAssertStrictCompat(t *testing.T) {
	t.Parallel()
	table := dbutil.BuildUpgradeTable().
		With(dbutil.WrapUpgrade(0, 1, 1, "v1", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
		With(dbutil.WrapUpgrade(1, 2, 2, "v2", dbutil.TxnModeOn, func(context.Context, *dbutil.Database) error { return nil })).
		Finish()
	dbguard.AssertStrictCompat(t, table)
}
