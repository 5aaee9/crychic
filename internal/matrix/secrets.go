// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/secretstore"
)

type LocalCredentialProtection uint32

const (
	LocalCredentialProtectionUnknown LocalCredentialProtection = iota
	LocalCredentialProtectionDisabled
	LocalCredentialProtectionSystemStorage
	LocalCredentialProtectionPassphrase
)

func (s *Service) LocalCredentialProtection() LocalCredentialProtection {
	return LocalCredentialProtection(s.localCredentialProtection.Load())
}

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

func deletePickleKey(dataDir string, secrets secretstore.Store) error {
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
