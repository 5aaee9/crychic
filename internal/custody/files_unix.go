// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux || darwin

package custody

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func availableDatabaseSpace(dir string) (uint64, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return 0, err
	}
	return uint64(fs.Bavail) * uint64(fs.Bsize), nil
}

func replaceDatabase(tmp, path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		dir.Close()
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
