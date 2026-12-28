// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTranscriptionCacheRoundTripAndDelete(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "cache.db")
	s, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Millisecond)
	expires := now.Add(time.Hour)
	s.PutTranscription("k1", "!r1:example.org", "$e1", []byte(`{"text":"hello"}`), expires, now)
	s.PutTranscription("k2", "!r1:example.org", "$e2", []byte(`{"text":"world"}`), expires, now)
	s.PutTranscription("k3", "!r2:example.org", "$e3", []byte(`{"text":"other"}`), expires, now)
	s.PutTranscription("expired", "!r2:example.org", "$e4", []byte(`{"text":"old"}`), now.Add(-time.Second), now)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()

	got, gotExp, ok := reopened.GetTranscription("k1", now)
	if !ok || string(got) != `{"text":"hello"}` || !gotExp.Equal(expires) {
		t.Fatalf("GetTranscription(k1) = (%q, %v, %v)", string(got), gotExp, ok)
	}
	if _, _, ok := reopened.GetTranscription("expired", now); ok {
		t.Fatal("GetTranscription returned expired entry")
	}

	reopened.DeleteMessageTranscriptions("!r1:example.org", "$e1")
	if _, _, ok := reopened.GetTranscription("k1", now); ok {
		t.Fatal("k1 still present after DeleteMessageTranscriptions")
	}
	if _, _, ok := reopened.GetTranscription("k2", now); !ok {
		t.Fatal("k2 removed by DeleteMessageTranscriptions for $e1")
	}

	if err := reopened.DeleteRoomTranscriptions("!r1:example.org"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := reopened.GetTranscription("k2", now); ok {
		t.Fatal("k2 still present after DeleteRoomTranscriptions")
	}
	if _, _, ok := reopened.GetTranscription("k3", now); !ok {
		t.Fatal("k3 removed by DeleteRoomTranscriptions for !r1")
	}

	reopened.ClearTranscriptions()
	if _, _, ok := reopened.GetTranscription("k3", now); ok {
		t.Fatal("k3 still present after ClearTranscriptions")
	}
}
