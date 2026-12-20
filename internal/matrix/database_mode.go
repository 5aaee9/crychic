// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"crychic/internal/config"
	"crychic/internal/secretstore"
)

// The migration journal belongs with matrix.db, not preferences: resetting
// preferences must never switch a database back to plaintext.
type DatabaseMode string

const (
	DatabasePlain          DatabaseMode = "plain"
	DatabaseEncrypted      DatabaseMode = "encrypted"
	DatabaseEnablePending  DatabaseMode = "enable"
	DatabaseDisablePending DatabaseMode = "disable"
)

func (s *Service) DatabaseMode() (DatabaseMode, error) {
	if s.prefs == nil {
		return DatabasePlain, nil
	}
	mode, err := s.prefs.DatabaseMode(context.Background())
	return DatabaseMode(mode), err
}

// ScheduleDatabaseEncryption only records intent. A live session cannot
// exist between the two swaps, so cancelling here never rolls back a swap.
func (s *Service) ScheduleDatabaseEncryption(enable bool) error {
	mode, err := s.DatabaseMode()
	if err != nil {
		return err
	}
	switch {
	case enable && mode == DatabasePlain:
		keys, err := loadDatabaseKeys(s.dirs.Data, s.secrets)
		if err != nil {
			return err
		}
		keys.clear()
		mode = DatabaseEnablePending
	case !enable && mode == DatabaseEncrypted:
		mode = DatabaseDisablePending
	case enable && mode == DatabaseDisablePending:
		mode = DatabaseEncrypted
	case !enable && mode == DatabaseEnablePending:
		mode = DatabasePlain
	default:
		return nil
	}
	if s.prefs == nil {
		return errors.New("missing account settings")
	}
	return s.prefs.SetDatabaseMode(context.Background(), string(mode))
}

func prepareAccountDatabases(ctx context.Context, dirs config.Dirs, store secretstore.Store, prefs *config.AccountPrefsStore) (databaseKeys, error) {
	raw, err := prefs.DatabaseMode(ctx)
	mode := DatabaseMode(raw)
	if err != nil {
		return databaseKeys{}, err
	}
	path := filepath.Join(dirs.Data, "matrix.db")
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) && mode == DatabasePlain {
		return databaseKeys{}, nil
	}
	if err != nil {
		return databaseKeys{}, err
	}
	// A lost journal must not create a plaintext cache or fallback pickle key.
	if mode == DatabasePlain && info.Size() > 0 {
		encrypted, err := encryptedHeader(path)
		if err != nil {
			return databaseKeys{}, err
		}
		if encrypted {
			return databaseKeys{}, errors.New("expected a plaintext Matrix database")
		}
	}
	if mode == DatabaseEnablePending || mode == DatabaseDisablePending {
		enabled := mode == DatabaseEnablePending
		if err = MigrateDatabaseEncryption(ctx, dirs, store, enabled); err != nil {
			return databaseKeys{}, err
		}
		mode = DatabasePlain
		if enabled {
			mode = DatabaseEncrypted
		}
		if err = prefs.SetDatabaseMode(ctx, string(mode)); err != nil {
			return databaseKeys{}, err
		}
	}
	return mode.keys(dirs.Data, store)
}

func (mode DatabaseMode) keys(dir string, store secretstore.Store) (databaseKeys, error) {
	if mode == DatabaseEncrypted || mode == DatabaseDisablePending {
		return loadDatabaseKeys(dir, store)
	}
	return databaseKeys{}, nil
}

func PendingStartupMigration(ctx context.Context, db *config.SettingsDB) DatabaseMode {
	mode, _ := db.PendingDatabaseMigration(ctx)
	return DatabaseMode(mode)
}

func detectDiskDatabaseMode(dirs config.Dirs) (DatabaseMode, bool, error) {
	matrix, err := encryptedHeader(filepath.Join(dirs.Data, "matrix.db"))
	if err != nil {
		return "", false, err
	}
	cache, err := encryptedHeader(filepath.Join(dirs.Cache, "cache.db"))
	if errors.Is(err, os.ErrNotExist) {
		cache = matrix
	} else if err != nil || matrix != cache {
		return "", false, err
	}
	if matrix {
		return DatabaseEncrypted, true, nil
	}
	return DatabasePlain, true, nil
}
