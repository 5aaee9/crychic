// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"crychic/internal/config"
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

func (mode DatabaseMode) pending() bool {
	return mode == DatabaseEnablePending || mode == DatabaseDisablePending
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
