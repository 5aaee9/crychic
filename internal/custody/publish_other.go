// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !android

package custody

import (
	"errors"
	"os"
	"path/filepath"
)

// publishNewFile makes complete contents visible without replacing an existing file.
func publishNewFile(path string, raw []byte) (bool, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".crychic-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(raw); err != nil {
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Link(tmp.Name(), path); errors.Is(err, os.ErrExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}
