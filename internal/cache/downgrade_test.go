// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/liustack/sqlite"

	"crychic/internal/dbguard"
)

func TestCacheUpgradesStrictCompat(t *testing.T) {
	dbguard.AssertStrictCompat(t, cacheUpgrades)
}

func TestOpenAdoptsUnversionedCacheDB(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "cache.db")
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `
		CREATE TABLE media_cache (
			key TEXT PRIMARY KEY, mime_type TEXT NOT NULL, data BLOB NOT NULL,
			size_bytes INTEGER NOT NULL, accessed_at INTEGER NOT NULL
		);
		INSERT INTO media_cache (key, mime_type, data, size_bytes, accessed_at)
		VALUES ('mxc://example.org/1', 'image/png', X'89504E47', 4, 4102444800000);
	`
	if _, err := raw.ExecContext(t.Context(), legacy); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path, 0)
	if err != nil {
		t.Fatalf("Open unversioned cache.db: %v", err)
	}
	defer func() { _ = s.Close() }()

	var ver, compat int
	if err := s.db.QueryRowContext(t.Context(), "SELECT version, compat FROM version").Scan(&ver, &compat); err != nil {
		t.Fatalf("read version table: %v", err)
	}
	if ver != len(cacheUpgrades) || compat != ver {
		t.Fatalf("version=(%d,%d), want (%d,%d)", ver, compat, len(cacheUpgrades), len(cacheUpgrades))
	}
	got, mime, ok, err := s.GetMedia(t.Context(), "mxc://example.org/1")
	if err != nil || !ok || mime != "image/png" || len(got) != 4 {
		t.Fatalf("existing row lost after adoption: ok=%v mime=%q len=%d err=%v", ok, mime, len(got), err)
	}
}

func TestOpenRejectsNewerCacheDB(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "cache.db")
	raw, err := sqlite.Open("file:" + filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(t.Context(), "CREATE TABLE version (version INTEGER, compat INTEGER); INSERT INTO version VALUES (99, 1);"); err != nil {
		_ = raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := Open(path, 0); !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("Open future cache.db = %v, want ErrDatabaseDowngrade", err)
	}
}
