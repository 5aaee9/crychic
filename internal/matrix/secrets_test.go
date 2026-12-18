// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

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

type testSecrets struct {
	values            map[string]string
	readErr, writeErr error
}

func (s *testSecrets) Get(name string) (string, bool, error) {
	value, ok := s.values[name]
	return value, ok, s.readErr
}
func (s *testSecrets) Set(name, value string) error {
	if s.writeErr != nil {
		return s.writeErr
	}
	if s.values == nil {
		s.values = make(map[string]string)
	}
	s.values[name] = value
	return nil
}
func (s *testSecrets) Delete(name string) error { delete(s.values, name); return nil }

func loadKey(t *testing.T, path string, store secretstore.Store) ([]byte, bool, error) {
	t.Helper()
	return loadOrCreatePickleKey(path, store, zerolog.Nop())
}

func TestDeletePickleKeyRemovesKeyWithoutCreatingSecretsID(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	s := &testSecrets{}
	if err := deletePickleKey(d, s); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(d, "secrets.id")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected secrets.id: %v", err)
	}
	loadKey(t, filepath.Join(d, "pickle.key"), s)
	if len(s.values) != 1 {
		t.Fatal("missing key")
	}
	if err := deletePickleKey(d, s); err != nil || len(s.values) != 0 {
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
	store := &testSecrets{writeErr: errors.New("locked")}
	got, secure, err := loadKey(t, path, store)
	if err != nil || secure || !bytes.Equal(got, key) {
		t.Fatalf("refused move: secure=%v err=%v", secure, err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, key) {
		t.Fatal("legacy key changed after failure")
	}
	store.writeErr = nil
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
	for _, store := range []*testSecrets{
		{readErr: core.ErrSecretsUnavailable},
		{writeErr: core.ErrSecretsUnavailable},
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
	if _, _, err := loadKey(t, path, &testSecrets{readErr: core.ErrSecretsUnavailable}); err == nil {
		t.Fatal("replaced a key that secure storage cannot reach")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created a replacement key file")
	}
}

func TestSecurePickleKeyCreateFailure(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "pickle.key")
	if _, _, err := loadKey(t, path, &testSecrets{writeErr: errors.New("dismissed")}); err == nil {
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
	store := &testSecrets{readErr: errors.New("unavailable")}
	if _, _, err := loadKey(t, path, store); err == nil {
		t.Fatal("expected read failure")
	}
	if len(store.values) != 0 {
		t.Fatal("wrote after a read failure")
	}
	store.readErr = nil
	if err := os.WriteFile(filepath.Join(dir, "matrix.db"), []byte("existing database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadKey(t, path, store); err == nil {
		t.Fatal("replaced a missing key for existing data")
	}
	if len(store.values) != 0 {
		t.Fatal("generated a replacement key")
	}
}
