// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package configtest opens settings databases for tests.
package configtest

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"testing"

	"crychic/internal/config"
)

// DB opens the settings database in dir, closing it when the test ends.
func DB(t testing.TB, dir string) *config.SettingsDB {
	t.Helper()
	db, err := config.OpenSettingsDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// PrefsStore holds initial and saves changes to the settings database in dir.
func PrefsStore(t testing.TB, dir string, initial config.Preferences) *config.PrefsStore {
	t.Helper()
	return config.NewPrefsStore(DB(t, dir), initial)
}

// OpenPrefsStore loads the device settings saved in dirs.Data, moving them
// from dirs.Config the first time, as at launch.
func OpenPrefsStore(t testing.TB, dirs config.Dirs) *config.PrefsStore {
	t.Helper()
	s, err := config.OpenPrefsStore(context.Background(), DB(t, dirs.Data), dirs.Config, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// LoadPreferences reads the device settings saved in dir, as the next launch
// would.
func LoadPreferences(t testing.TB, dir string) config.Preferences {
	t.Helper()
	return OpenPrefsStore(t, config.Dirs{Config: t.TempDir(), Data: dir}).Get()
}

// AccountPrefsStore holds initial for the account accountID and saves changes
// to the settings database in dir.
func AccountPrefsStore(t testing.TB, dir, accountID string, initial config.AccountPreferences) *config.AccountPrefsStore {
	t.Helper()
	return config.NewAccountPrefsStore(DB(t, dir), accountID, initial)
}

// LoadAccountPreferences reads the settings of the account accountID saved in
// dir.
func LoadAccountPreferences(t testing.TB, dir, accountID string) config.AccountPreferences {
	t.Helper()
	s, err := config.OpenAccountPrefsStore(context.Background(), DB(t, dir), accountID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s.Get()
}

// WriteLegacyPreferences writes p as the preferences.json older versions
// kept in dir.
func WriteLegacyPreferences(t testing.TB, dir string, p config.Preferences) {
	t.Helper()
	raw, err := json.Marshal(p, json.Deterministic(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
