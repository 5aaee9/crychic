// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package custody

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog"

	"crychic/internal/secretstore"
)

type profileSecrets struct {
	secretstore.Store
	prefix string
}

func (s profileSecrets) Get(account string) (string, bool, error) {
	return s.Store.Get(s.prefix + account)
}
func (s profileSecrets) Set(account, value string) error {
	return s.Store.Set(s.prefix+account, value)
}
func (s profileSecrets) Delete(account string) error { return s.Store.Delete(s.prefix + account) }
func (s profileSecrets) DescribeBackend() secretstore.BackendInfo {
	return secretstore.Describe(s.Store)
}

func DeletePickleKey(dataDir string, secrets secretstore.Store) error {
	if secrets == nil || dataDir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(dataDir, "secrets.id")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	ps, err := secretsForProfile(dataDir, secrets)
	if err != nil {
		return err
	}
	err = ps.Delete(pickleKeySecret)
	if errors.Is(err, core.ErrSecretsUnavailable) {
		return nil
	}
	return err
}

// deleteSystemKey deletes an account's key from secure storage, then the ID
// that names it. A failure keeps the ID, without which the key could never be
// found again.
func deleteSystemKey(dataDir string, secrets secretstore.Store) error {
	path := filepath.Join(dataDir, "secrets.id")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	ps, err := secretsForProfile(dataDir, secrets)
	if err != nil {
		return err
	}
	if err := ps.Delete(pickleKeySecret); err != nil {
		return err
	}
	return os.Remove(path)
}

func secretsForProfile(dataDir string, store secretstore.Store) (secretstore.Store, error) {
	path := filepath.Join(dataDir, "secrets.id")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		id := make([]byte, 32)
		if _, err := rand.Read(id); err != nil {
			return nil, err
		}
		if _, err := publishNewFile(path, []byte(hex.EncodeToString(id))); err != nil {
			return nil, err
		}
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read secure storage ID: %w", err)
	}
	value := strings.TrimSpace(string(raw))
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid secure storage ID")
	}
	return profileSecrets{Store: store, prefix: value + "/"}, nil
}

func readPickleKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 32 {
		return raw, nil
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid pickle key: expected 32 raw bytes or 64 hexadecimal digits")
	}
	return decoded, nil
}

const pickleKeySecret = "matrix-pickle-key"

func decodeSecurePickleKey(value string) ([]byte, error) {
	key, err := hex.DecodeString(strings.TrimSpace(value))
	if err != nil || len(key) != 32 {
		clear(key)
		return nil, errors.New("invalid secure pickle key: expected 64 hexadecimal digits")
	}
	return key, nil
}

// LoadOrCreatePickleKey returns the local data key and whether secure storage
// holds it. Without secure storage, or when the system has none, the key stays
// in the file at path. A key file that secure storage refuses stays in use and
// moves on a later launch.
func LoadOrCreatePickleKey(path string, secrets secretstore.Store, log zerolog.Logger) ([]byte, bool, error) {
	if secrets != nil {
		var err error
		secrets, err = secretsForProfile(filepath.Dir(path), secrets)
		if err != nil {
			return nil, false, err
		}
		value, ok, err := secrets.Get(pickleKeySecret)
		switch {
		case errors.Is(err, core.ErrSecretsUnavailable):
			log.Warn().Err(err).Msg("Secure storage is unavailable; keeping the local data key in a file")
			secrets = nil
		case err != nil:
			return nil, false, fmt.Errorf("read pickle key from secure storage: %w", err)
		case ok:
			key, err := decodeSecurePickleKey(value)
			if err != nil {
				return nil, false, err
			}
			if legacy, err := readPickleKey(path); err == nil {
				if !slices.Equal(legacy, key) {
					return nil, false, errors.New("legacy and secure pickle keys differ")
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, false, err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, false, err
			}
			return key, true, nil
		}
	}

	key, err := readPickleKey(path)
	if err == nil {
		if secrets == nil {
			return key, false, nil
		}
		if err := secrets.Set(pickleKeySecret, hex.EncodeToString(key)); err != nil {
			log.Warn().Err(err).Msg("Could not move the local data key to secure storage; keeping it in a file")
			return key, false, nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, false, fmt.Errorf("remove migrated pickle key: %w", err)
		}
		return key, true, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}

	// A new key cannot open existing data: a key that secure storage lost or
	// cannot reach must not be replaced.
	info, err := os.Stat(filepath.Join(filepath.Dir(path), "matrix.db"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	if err == nil && info.Size() > 0 {
		return nil, false, errors.New("pickle key is missing for existing local data")
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, false, err
	}
	if secrets != nil {
		err := secrets.Set(pickleKeySecret, hex.EncodeToString(key))
		if err == nil {
			return key, true, nil
		}
		if !errors.Is(err, core.ErrSecretsUnavailable) {
			return nil, false, fmt.Errorf("create pickle key in secure storage: %w", err)
		}
		log.Warn().Err(err).Msg("Secure storage is unavailable; keeping the local data key in a file")
	}
	created, err := publishNewFile(path, []byte(hex.EncodeToString(key)))
	if err != nil {
		return nil, false, err
	}
	if !created {
		key, err = readPickleKey(path)
	}
	return key, false, err
}

// readExistingPickleKey reads an account's 32-byte root key without writing to
// secure storage or disk.
func readExistingPickleKey(dataDir string, store secretstore.Store) ([]byte, error) {
	legacyPath := filepath.Join(dataDir, "pickle.key")
	legacyKey, legacyErr := readPickleKey(legacyPath)
	if legacyErr != nil && !errors.Is(legacyErr, os.ErrNotExist) {
		return nil, legacyErr
	}
	defer func() {
		if legacyKey != nil {
			clear(legacyKey)
		}
	}()

	var secureKey []byte
	if store != nil {
		if _, err := os.Stat(filepath.Join(dataDir, "secrets.id")); err == nil {
			ps, err := secretsForProfile(dataDir, store)
			if err != nil {
				return nil, err
			}
			value, ok, err := ps.Get(pickleKeySecret)
			switch {
			case errors.Is(err, core.ErrSecretsUnavailable):
			case err != nil:
				return nil, fmt.Errorf("read pickle key from secure storage: %w", err)
			case ok:
				secureKey, err = decodeSecurePickleKey(value)
				if err != nil {
					return nil, err
				}
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if secureKey != nil {
		if legacyKey != nil && !bytes.Equal(legacyKey, secureKey) {
			clear(secureKey)
			return nil, errors.New("legacy and secure pickle keys differ")
		}
		return secureKey, nil
	}
	if legacyKey != nil {
		return append([]byte(nil), legacyKey...), nil
	}
	return nil, errors.New("pickle key is missing")
}

// SystemKeys loads the keys an account in mode opens its databases with. It
// returns none unless the databases are encrypted.
func SystemKeys(dir string, store secretstore.Store, mode DatabaseMode) (Keys, error) {
	if mode == DatabaseEncrypted || mode == DatabaseDisablePending {
		return loadDatabaseKeys(dir, store)
	}
	return Keys{}, nil
}

// Migration must never create a replacement key or use a key stored beside the database.
func loadDatabaseKeys(dir string, store secretstore.Store) (Keys, error) {
	if store == nil {
		return Keys{}, ErrDatabaseEncryptionUnavailable
	}
	if _, err := os.Stat(filepath.Join(dir, "secrets.id")); err != nil {
		return Keys{}, err
	}
	profile, err := secretsForProfile(dir, store)
	if err != nil {
		return Keys{}, err
	}
	value, ok, err := profile.Get(pickleKeySecret)
	if errors.Is(err, core.ErrSecretsUnavailable) {
		return Keys{}, fmt.Errorf("%w: %w", ErrDatabaseEncryptionUnavailable, err)
	}
	if err != nil {
		return Keys{}, err
	}
	if !ok {
		return Keys{}, errors.New("secure pickle key is missing")
	}
	root, err := decodeSecurePickleKey(value)
	if err != nil {
		return Keys{}, err
	}
	// A copy left by an interrupted change goes once the databases are open.
	local, err := readPickleKey(filepath.Join(dir, "pickle.key"))
	if !errors.Is(err, os.ErrNotExist) {
		same := err == nil && bytes.Equal(local, root)
		clear(local)
		if !same {
			clear(root)
			return Keys{}, errors.Join(errors.New("another local key exists on disk"), err)
		}
	}
	return deriveDatabaseKeys(root, LocalCredentialProtectionSystemStorage)
}

func createSecureDatabaseKeys(dir string, store secretstore.Store) (Keys, error) {
	if store == nil {
		return Keys{}, ErrDatabaseEncryptionUnavailable
	}
	profile, err := secretsForProfile(dir, store)
	if err != nil {
		return Keys{}, err
	}
	root := make([]byte, 32)
	if _, err := rand.Read(root); err != nil {
		return Keys{}, err
	}
	if err = profile.Set(pickleKeySecret, hex.EncodeToString(root)); err != nil {
		clear(root)
		if errors.Is(err, core.ErrSecretsUnavailable) {
			err = fmt.Errorf("%w: %w", ErrDatabaseEncryptionUnavailable, err)
		}
		return Keys{}, err
	}
	return deriveDatabaseKeys(root, LocalCredentialProtectionSystemStorage)
}

// HasLegacyKeyFile reports whether the root key is stored beside the database.
func HasLegacyKeyFile(dataDir string) bool {
	_, err := os.Lstat(filepath.Join(dataDir, "pickle.key"))
	return err == nil
}

// SecretProfileID returns the start of the ID that names an account's
// secrets, or nothing when it has none.
func SecretProfileID(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, "secrets.id"))
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(raw))
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return ""
	}
	return value[:8]
}
