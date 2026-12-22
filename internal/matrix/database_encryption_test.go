// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"

	"crychic/internal/custody"
	"crychic/internal/dbguard"
)

func TestAccountDatabaseEncryptionRestart(t *testing.T) {
	m, vault := loadedAccounts(t)
	ctx := t.Context()
	a := m.ActiveSession()
	checkMode := func(want custody.DatabaseMode) {
		t.Helper()
		if got, err := a.Service.DatabaseMode(); err != nil || got != want {
			t.Fatalf("mode %q, want %q: %v", got, want, err)
		}
	}
	setMode := func(mode custody.DatabaseMode) {
		t.Helper()
		if err := a.Prefs.SetDatabaseMode(ctx, string(mode)); err != nil {
			t.Fatal(err)
		}
	}
	restart := func() {
		t.Helper()
		m.FlushAndStop()
		m = NewAccountManager(m.baseDirs, m.globalPrefs, zerolog.Nop(), vault)
		t.Cleanup(m.FlushAndStop)
		if err := m.LoadLocal(ctx); err != nil {
			t.Fatal(err)
		}
		a = m.ActiveSession()
		if a == nil || a.ID != "a" || m.AccountCount() != 2 {
			t.Fatal("lost account")
		}
		data, _, ok, err := a.Cache.GetMedia(ctx, "marker")
		if err != nil || !ok || string(data) != "preserved" {
			t.Fatal("lost cached media", err)
		}
	}
	checkMode(custody.DatabasePlain)
	if err := a.Cache.PutMedia(ctx, "marker", "image/png", []byte("preserved")); err != nil {
		t.Fatal(err)
	}
	setMode(custody.DatabaseEnablePending)
	restart()
	checkMode(custody.DatabaseEncrypted)
	for _, session := range m.Sessions() {
		for _, path := range []string{filepath.Join(session.Dirs.Data, "matrix.db"), filepath.Join(session.Dirs.Cache, "cache.db")} {
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.HasPrefix(raw, []byte("SQLite format 3")) == (session.ID == "a") {
				t.Fatal("unexpected database format", path)
			}
		}
	}
	restart()
	checkMode(custody.DatabaseEncrypted)
	setMode(custody.DatabaseDisablePending)
	restart()
	checkMode(custody.DatabasePlain)
	restart()
}

func TestPendingEncryptionPreflightBlocksDowngrade(t *testing.T) {
	m, vault := loadedAccounts(t)
	a, b := m.Session("a"), m.Session("b")
	for _, s := range []*AccountSession{a, b} {
		if err := s.Prefs.SetDatabaseMode(t.Context(), string(custody.DatabaseEnablePending)); err != nil {
			t.Fatal(err)
		}
	}
	m.FlushAndStop()
	ctx := t.Context()
	keys, err := m.custody.PrepareDatabases(ctx, custody.Account{ID: b.ID, Dirs: b.Dirs})
	if err != nil {
		t.Fatal(err)
	}
	defer keys.Clear()
	// A crash after both swaps leaves the intent but not the final mode.
	if err := m.globalPrefs.DB().SetDatabaseMode(ctx, b.ID, string(custody.DatabaseEnablePending)); err != nil {
		t.Fatal(err)
	}
	db, err := custody.OpenMatrixDB(dbguard.FileURI(filepath.Join(b.Dirs.Cache, "cache.db"), ""), keys.Cache)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, "UPDATE version SET version=999,compat=999")
	if err = errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	next := NewAccountManager(m.baseDirs, m.globalPrefs, zerolog.Nop(), vault)
	defer next.FlushAndStop()
	if err = next.LoadLocal(ctx); !errors.Is(err, dbguard.ErrDatabaseDowngrade) {
		t.Fatalf("expected downgrade refusal, got %v", err)
	}
	if encrypted, err := custody.EncryptedHeader(filepath.Join(a.Dirs.Data, "matrix.db")); err != nil || encrypted {
		t.Fatalf("first account migrated before preflight finished: %v", err)
	}
}
