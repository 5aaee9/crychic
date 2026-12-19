// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

const (
	accountsFile           = "accounts.json"
	accountsDirName        = "accounts"
	accountRegistryVersion = 1
)

var saveAccountsMu sync.Mutex

type AccountEntry struct {
	IsGuest       bool   `json:"is_guest,omitempty"`
	ID            string `json:"id"`
	UserID        string `json:"user_id,omitempty"`
	HomeserverURL string `json:"homeserver_url,omitempty"`
	DisplayName   string `json:"display_name,omitempty"`
	AvatarMXC     string `json:"avatar_mxc,omitempty"`
	// MigratePrefs marks an account moved from a single-account install whose
	// preferences still need importing from the legacy device file.
	MigratePrefs bool `json:"migrate_prefs,omitempty"`
}

type AccountRegistry struct {
	Version         int            `json:"version"`
	ActiveAccountID string         `json:"active_account_id,omitempty"`
	Accounts        []AccountEntry `json:"accounts,omitempty"`
}

func NewAccountID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(id[:]), nil
}

func ValidAccountID(id string) bool {
	if len(id) == 0 || len(id) > 64 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func AccountDirs(base Dirs, accountID string) (Dirs, error) {
	if !ValidAccountID(accountID) {
		return Dirs{}, fmt.Errorf("invalid account ID %q", accountID)
	}
	subdir := func(root string) string {
		if root == "" {
			return ""
		}
		return filepath.Join(root, accountsDirName, accountID)
	}
	return Dirs{Config: subdir(base.Config), Data: subdir(base.Data), Cache: subdir(base.Cache), Logs: base.Logs}, nil
}

func (r AccountRegistry) Clone() AccountRegistry {
	r.Accounts = slices.Clone(r.Accounts)
	return r
}

func (r AccountRegistry) Find(id string) (AccountEntry, bool) {
	for _, e := range r.Accounts {
		if e.ID == id {
			return e, true
		}
	}
	return AccountEntry{}, false
}

func (r AccountRegistry) FindByUserID(userID string) (AccountEntry, bool) {
	for _, e := range r.Accounts {
		if userID != "" && e.UserID == userID {
			return e, true
		}
	}
	return AccountEntry{}, false
}

func (r *AccountRegistry) Normalize() {
	r.Version = accountRegistryVersion
	seen := make(map[string]bool)
	var accounts []AccountEntry
	for _, e := range r.Accounts {
		if ValidAccountID(e.ID) && !seen[e.ID] {
			accounts = append(accounts, e)
			seen[e.ID] = true
		}
	}
	r.Accounts = accounts
	if !seen[r.ActiveAccountID] {
		r.ActiveAccountID = ""
		if len(accounts) > 0 {
			r.ActiveAccountID = accounts[0].ID
		}
	}
}

func LoadAccountRegistry(configDir string) (AccountRegistry, bool, error) {
	if configDir == "" {
		return AccountRegistry{Version: accountRegistryVersion}, false, nil
	}
	raw, err := os.ReadFile(filepath.Join(configDir, accountsFile))
	if errors.Is(err, os.ErrNotExist) {
		return AccountRegistry{Version: accountRegistryVersion}, false, nil
	}
	if err != nil {
		return AccountRegistry{}, false, err
	}
	var reg AccountRegistry
	if err := json.Unmarshal(raw, &reg); err != nil {
		return AccountRegistry{}, false, err
	}
	reg.Normalize()
	return reg, true, nil
}

func SaveAccountRegistry(configDir string, reg AccountRegistry) error {
	if configDir == "" {
		return nil
	}
	reg.Normalize()
	saveAccountsMu.Lock()
	defer saveAccountsMu.Unlock()
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(reg, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return err
	}
	target := filepath.Join(configDir, accountsFile)
	tmp := target + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func interruptedAccount(data string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(data, accountsDirName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var id string
	for _, e := range entries {
		if !e.IsDir() || !ValidAccountID(e.Name()) {
			continue
		}
		if id != "" {
			return "", fmt.Errorf("multiple account directories in %s without %s", data, accountsFile)
		}
		id = e.Name()
	}
	return id, nil
}

func legacyAccountFiles(root string, names ...string) ([]string, error) {
	var files []string
	for _, name := range names {
		_, err := os.Lstat(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, name)
	}
	return files, nil
}

func moveAccountFiles(src, dst string, names []string) error {
	// Check the full database set before moving any of its sidecars.
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dst, name)); err == nil {
			return fmt.Errorf("%w: %s is in both %s and %s", errBothCopies, name, src, dst)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, name := range names {
		if err := os.Rename(filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			return err
		}
	}
	return nil
}

func MigrateSingleAccount(dirs Dirs, warn func(error)) (AccountRegistry, bool, error) {
	reg, found, err := LoadAccountRegistry(dirs.Config)
	if err != nil || found || dirs.Data == "" {
		return reg, false, err
	}
	id, err := interruptedAccount(dirs.Data)
	if err != nil {
		return AccountRegistry{}, false, err
	}
	files, err := legacyAccountFiles(dirs.Data, "matrix.db", "matrix.db-wal", "matrix.db-shm", "sliding_sync.json", "secrets.id", "pickle.key")
	if err != nil {
		return AccountRegistry{}, false, err
	}
	if id == "" {
		if len(files) == 0 {
			return reg, false, nil
		}
		id, err = NewAccountID()
		if err != nil {
			return AccountRegistry{}, false, err
		}
	}
	acc, err := AccountDirs(dirs, id)
	if err != nil {
		return AccountRegistry{}, false, err
	}
	for _, dir := range []string{acc.Data, acc.Config} {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return AccountRegistry{}, false, err
		}
	}
	if err := moveAccountFiles(dirs.Data, acc.Data, files); err != nil {
		return AccountRegistry{}, false, err
	}
	if dirs.Cache != "" {
		migrateAccountCache(dirs.Cache, acc.Cache, warn)
	}
	reg.ActiveAccountID = id
	reg.Accounts = []AccountEntry{{ID: id, MigratePrefs: true}}
	if err := SaveAccountRegistry(dirs.Config, reg); err != nil {
		return AccountRegistry{}, false, err
	}
	return reg, true, nil
}

func migrateAccountCache(src, dst string, warn func(error)) {
	if err := os.MkdirAll(dst, 0o700); err != nil {
		if warn != nil {
			warn(err)
		}
		return
	}
	for _, name := range []string{"cache.db", "cache.db-wal", "cache.db-shm", "media"} {
		files, err := legacyAccountFiles(src, name)
		if err == nil {
			err = moveAccountFiles(src, dst, files)
		}
		if err != nil && warn != nil {
			warn(err)
		}
	}
}

func accountRoots(d Dirs) []string {
	var roots []string
	for _, root := range []string{d.Config, d.Data, d.Cache} {
		if root != "" && !slices.Contains(roots, root) {
			roots = append(roots, root)
		}
	}
	return roots
}

func CleanupAccountDirs(base Dirs, accountID string) error {
	dirs, err := AccountDirs(base, accountID)
	if err != nil {
		return err
	}
	var errs []error
	for _, dir := range accountRoots(dirs) {
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func CleanupOrphanAccountDirs(base Dirs, reg AccountRegistry, warn func(error)) {
	known := make(map[string]bool)
	for _, e := range reg.Accounts {
		if ValidAccountID(e.ID) {
			known[e.ID] = true
		}
	}
	for _, root := range accountRoots(base) {
		path := filepath.Join(root, accountsDirName)
		entries, err := os.ReadDir(path)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) && warn != nil {
				warn(err)
			}
			continue
		}
		for _, entry := range entries {
			if known[entry.Name()] {
				continue
			}
			if err := os.RemoveAll(filepath.Join(path, entry.Name())); err != nil && warn != nil {
				warn(err)
			}
		}
	}
}
