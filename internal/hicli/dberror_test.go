// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"path/filepath"
	"testing"

	"github.com/liustack/sqlite"
)

func TestIsDatabaseBusyErrorDetectsSQLiteBusy(t *testing.T) {
	db, err := sqlite.Open("file:" + filepath.Join(t.TempDir(), "busy.db") + "?_txlock=deferred")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE stock (n INTEGER); INSERT INTO stock VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow("SELECT n FROM stock").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE stock SET n = 7"); err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec("UPDATE stock SET n = ?", n+1)
	if !isDatabaseBusyError(err) {
		t.Fatalf("write from a stale snapshot: %v, want a busy error", err)
	}
}
