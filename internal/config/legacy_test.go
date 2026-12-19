// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"crychic/internal/instance"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func legacyFixture(t *testing.T) (LegacyDirs, Dirs) {
	root := t.TempDir()
	old := LegacyDirs{
		Data:   filepath.Join(root, "share", "crychic"),
		Config: filepath.Join(root, "config", "crychic"),
		Cache:  filepath.Join(root, "cache", "crychic"),
	}
	d := Dirs{
		Config: filepath.Join(root, "config", "crychic.moe"),
		Data:   filepath.Join(root, "share", "crychic.moe"),
		Cache:  filepath.Join(root, "cache", "crychic.moe"),
		Logs:   filepath.Join(root, "state", "crychic.moe"),
	}
	writeTree(t, old.Data, map[string]string{"matrix.db": "db", "matrix.db-wal": "wal", "secrets.id": "id", "instance.lock": ""})
	writeTree(t, old.Config, map[string]string{"preferences.json": `{"language":"de"}`})
	writeTree(t, old.Cache, map[string]string{"cache.db": "cache", "media/ab": "pic"})
	// nsgo made the new directories empty before Crychic ran in them.
	if err := EnsureDirs(d); err != nil {
		t.Fatal(err)
	}
	return old, d
}

// The data directory's files arrive together, preferences join them, the cache moves, and the old directories are gone.
func TestMigrateLegacyMovesEverything(t *testing.T) {
	old, d := legacyFixture(t)
	var warnings []error
	var moved [][2]string
	if err := MigrateLegacy(old, d, func(from, to string) { moved = append(moved, [2]string{from, to}) }, func(err error) { warnings = append(warnings, err) }); err != nil {
		t.Fatal(err)
	}
	if len(warnings) > 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	wantMoved := [][2]string{
		{filepath.Join(old.Config, "preferences.json"), filepath.Join(d.Config, "preferences.json")},
		{old.Data, d.Data},
		{old.Cache, d.Cache},
	}
	if !slices.Equal(moved, wantMoved) {
		t.Fatalf("moved = %q, want %q", moved, wantMoved)
	}
	for name, want := range map[string]string{
		filepath.Join(d.Data, "matrix.db"):     "db",
		filepath.Join(d.Data, "matrix.db-wal"): "wal",
		filepath.Join(d.Data, "secrets.id"):    "id",
		filepath.Join(d.Cache, "cache.db"):     "cache",
		filepath.Join(d.Cache, "media", "ab"):  "pic",
	} {
		if got := readFile(t, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if got := mustReadLegacy(t, d.Config).Language; got != "de" {
		t.Errorf("Language = %q after the move, want de", got)
	}
	for _, dir := range []string{old.Data, old.Config, old.Cache} {
		if exists(dir) {
			t.Errorf("%s is left behind", dir)
		}
	}
	if exists(filepath.Join(d.Data, "instance.lock")) {
		t.Error("the old lock file moved into the new data directory")
	}

	// A second launch finds nothing to move.
	if err := MigrateLegacy(old, d, func(from, to string) { t.Errorf("moved %s again", from) }, func(err error) { t.Errorf("warning: %v", err) }); err != nil {
		t.Fatal(err)
	}
}

// An older build still holding its data directory keeps every file where it is.
func TestMigrateLegacyWaitsForARunningOldBuild(t *testing.T) {
	old, d := legacyFixture(t)
	lock, err := instance.Acquire(old.Data)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := MigrateLegacy(old, d, func(string, string) {}, func(error) {}); !errors.Is(err, ErrLegacyRunning) {
		t.Fatalf("err = %v, want ErrLegacyRunning", err)
	}
	if !exists(filepath.Join(old.Data, "matrix.db")) || !exists(filepath.Join(old.Config, "preferences.json")) || exists(filepath.Join(d.Data, "matrix.db")) {
		t.Fatal("files moved while the old build ran")
	}
}

// Two copies are never merged: the new directory's stays, the old one is left for the user.
func TestMigrateLegacyKeepsTheNewCopy(t *testing.T) {
	old, d := legacyFixture(t)
	writeTree(t, d.Data, map[string]string{"matrix.db": "new"})
	writeTree(t, d.Config, map[string]string{"preferences.json": `{"language":"fr"}`})
	var warnings []error
	if err := MigrateLegacy(old, d, func(string, string) {}, func(err error) { warnings = append(warnings, err) }); err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 {
		t.Fatalf("warnings = %v, want one about the old data directory", warnings)
	}
	if got := readFile(t, filepath.Join(d.Data, "matrix.db")); got != "new" {
		t.Fatalf("matrix.db = %q, want the new copy", got)
	}
	if exists(filepath.Join(d.Data, "secrets.id")) {
		t.Fatal("an old file joined the new copy")
	}
	if got := readFile(t, filepath.Join(old.Data, "matrix.db")); got != "db" {
		t.Fatalf("the old matrix.db = %q, want it kept", got)
	}
	if got := mustReadLegacy(t, d.Config).Language; got != "fr" {
		t.Fatalf("Language = %q, want the new copy's", got)
	}
}

// On macOS and Windows the old data and config directories were one.
func TestMigrateLegacySharedDataAndConfig(t *testing.T) {
	root := t.TempDir()
	oldDir := filepath.Join(root, "Application Support", "crychic")
	old := LegacyDirs{Data: oldDir, Config: oldDir, Cache: filepath.Join(root, "Caches", "crychic")}
	d := Dirs{Config: filepath.Join(root, "Application Support", "crychic.moe"), Data: filepath.Join(root, "Application Support", "crychic.moe"), Cache: filepath.Join(root, "Caches", "crychic.moe"), Logs: filepath.Join(root, "Logs")}
	writeTree(t, oldDir, map[string]string{"matrix.db": "db", "secrets.id": "id", "preferences.json": `{"language":"de"}`})
	if err := MigrateLegacy(old, d, func(string, string) {}, func(err error) { t.Errorf("warning: %v", err) }); err != nil {
		t.Fatal(err)
	}
	if got := mustReadLegacy(t, d.Config).Language; got != "de" || readFile(t, filepath.Join(d.Data, "secrets.id")) != "id" {
		t.Fatalf("Language = %q; the data did not arrive", got)
	}
	if exists(oldDir) {
		t.Fatal("the old directory is left behind")
	}
}
