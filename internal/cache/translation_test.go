// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTranslationCachePersistsExpiresAndClears(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cache.db")
	now := time.Now().Truncate(time.Millisecond)

	store, err := Open(dbPath, 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	store.PutTranslation("k1", "!r:example.org", "$e1", []byte("hello"), now.Add(time.Hour), now)
	store.PutTranslation("k2", "!r:example.org", "$e2", []byte("soon"), now.Add(time.Second), now)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(dbPath, 8*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	got, exp, ok := reopened.GetTranslation("k1", now.Add(time.Minute))
	if !ok || string(got) != "hello" || !exp.Equal(now.Add(time.Hour)) {
		t.Fatalf("GetTranslation(k1) = %q, %v, %v", got, exp, ok)
	}
	if _, _, ok := reopened.GetTranslation("k2", now.Add(2*time.Second)); ok {
		t.Fatal("expired translation returned from disk cache")
	}

	reopened.DeleteMessageTranslations("!r:example.org", "$e1")
	if _, _, ok := reopened.GetTranslation("k1", now.Add(time.Minute)); ok {
		t.Fatal("deleted message translation survived")
	}

	reopened.PutTranslation("k3", "!r:example.org", "$e3", []byte("bye"), now.Add(time.Hour), now)
	reopened.ClearTranslations()
	if _, _, ok := reopened.GetTranslation("k3", now.Add(time.Minute)); ok {
		t.Fatal("translation survived ClearTranslations")
	}
}
