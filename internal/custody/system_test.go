// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"

	"crychic/internal/secretstore"
	"crychic/internal/secretstore/secretstoretest"
)

func loadKey(t *testing.T, path string, store secretstore.Store) ([]byte, bool, error) {
	t.Helper()
	return LoadOrCreatePickleKey(path, store, zerolog.Nop())
}

func TestDeletePickleKeyRemovesKeyWithoutCreatingSecretsID(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	s := &secretstoretest.Faulty{}
	if err := DeletePickleKey(d, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "secrets.id")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected secrets.id: %v", err)
	}
	loadKey(t, filepath.Join(d, "pickle.key"), s)
	if len(s.Values) != 1 {
		t.Fatal("missing key")
	}
	if err := DeletePickleKey(d, s); err != nil || len(s.Values) != 0 {
		t.Fatalf("key not removed: %v", err)
	}
}

func TestSecurePickleKeyMigrationRetry(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "pickle.key")
	key := bytes.Repeat([]byte{0xab}, 32)
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	// A refused move keeps the key file in use.
	store := &secretstoretest.Faulty{WriteErr: errors.New("locked")}
	got, secure, err := loadKey(t, path, store)
	if err != nil || secure || !bytes.Equal(got, key) {
		t.Fatalf("refused move: secure=%v err=%v", secure, err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, key) {
		t.Fatal("legacy key changed after failure")
	}
	store.WriteErr = nil
	got, secure, err = loadKey(t, path, store)
	if err != nil || !secure || !bytes.Equal(got, key) {
		t.Fatalf("migration: secure=%v err=%v", secure, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy key remains")
	}
	got, secure, err = loadKey(t, path, store)
	if err != nil || !secure || !bytes.Equal(got, key) {
		t.Fatalf("restart: secure=%v err=%v", secure, err)
	}
	// A crash after the store write leaves a file that the next launch cleans up.
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadKey(t, path, store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("interrupted migration was not completed")
	}
}

func TestSecurePickleKeyUnavailableKeepsFile(t *testing.T) {
	t.Parallel()
	for _, store := range []*secretstoretest.Faulty{
		{ReadErr: core.ErrSecretsUnavailable},
		{WriteErr: core.ErrSecretsUnavailable},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "pickle.key")
		key, secure, err := loadKey(t, path, store)
		if err != nil || secure {
			t.Fatalf("new key: secure=%v err=%v", secure, err)
		}
		if got, err := readPickleKey(path); err != nil || !bytes.Equal(got, key) {
			t.Fatalf("key file: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "matrix.db"), []byte("existing database"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, secure, err := loadKey(t, path, store)
		if err != nil || secure || !bytes.Equal(got, key) {
			t.Fatalf("restart: secure=%v err=%v", secure, err)
		}
	}
}

func TestSecurePickleKeyUnavailableKeepsMissingKeyAnError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "matrix.db"), []byte("existing database"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pickle.key")
	if _, _, err := loadKey(t, path, &secretstoretest.Faulty{ReadErr: core.ErrSecretsUnavailable}); err == nil {
		t.Fatal("replaced a key that secure storage cannot reach")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a replacement key file")
	}
}

func TestSecurePickleKeyCreateFailure(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "pickle.key")
	if _, _, err := loadKey(t, path, &secretstoretest.Faulty{WriteErr: errors.New("dismissed")}); err == nil {
		t.Fatal("expected create failure")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a key file after a refused write")
	}
}

func TestSecurePickleKeyProfileIsolationAndMove(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	first := filepath.Join(root, "first")
	second := filepath.Join(root, "second")
	for _, dir := range []string{first, second} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	store := &secretstoretest.Memory{}
	key, _, err := loadKey(t, filepath.Join(first, "pickle.key"), store)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := loadKey(t, filepath.Join(second, "pickle.key"), store)
	if err != nil || bytes.Equal(key, other) {
		t.Fatalf("profiles share a key: %v", err)
	}
	moved := filepath.Join(root, "moved")
	if err := os.Rename(first, moved); err != nil {
		t.Fatal(err)
	}
	got, _, err := loadKey(t, filepath.Join(moved, "pickle.key"), store)
	if err != nil || !bytes.Equal(got, key) {
		t.Fatalf("moved profile: %v", err)
	}
	if _, err := os.Stat(filepath.Join(moved, "pickle.key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a plaintext key")
	}
}

func TestSecurePickleKeyFailurePreservesData(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "pickle.key")
	store := &secretstoretest.Faulty{ReadErr: errors.New("unavailable")}
	if _, _, err := loadKey(t, path, store); err == nil {
		t.Fatal("expected read failure")
	}
	if len(store.Values) != 0 {
		t.Fatal("wrote after a read failure")
	}
	store.ReadErr = nil
	if err := os.WriteFile(filepath.Join(dir, "matrix.db"), []byte("existing database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadKey(t, path, store); err == nil {
		t.Fatal("replaced a missing key for existing data")
	}
	if len(store.Values) != 0 {
		t.Fatal("generated a replacement key")
	}
}
