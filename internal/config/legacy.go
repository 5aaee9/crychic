// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"crychic/internal/instance"
)

// ErrLegacyRunning reports that a Crychic build from before the move to
// nsgo's directories still runs on the old data directory.
var ErrLegacyRunning = errors.New("an older Crychic is still running")

// LegacyDirs are the directories Crychic kept its files in before it used
// nsgo's, named crychic rather than by the app's ID: on Linux the XDG data,
// config and cache homes, and elsewhere the user config directory, which
// held both data and preferences, and the user cache directory.
type LegacyDirs struct {
	Data, Config, Cache string
}

// DefaultLegacyDirs returns where builds before the move kept their files.
func DefaultLegacyDirs() LegacyDirs {
	home, _ := os.UserHomeDir()
	under := func(dir, fallback string) string {
		if dir == "" {
			if home == "" {
				return ""
			}
			dir = filepath.Join(home, fallback)
		}
		return filepath.Join(dir, "crychic")
	}
	cfg, _ := os.UserConfigDir()
	cache, _ := os.UserCacheDir()
	d := LegacyDirs{Config: under(cfg, ".config"), Cache: under(cache, ".cache")}
	switch runtime.GOOS {
	case "darwin", "windows":
		d.Data = d.Config
	default:
		d.Data = under(os.Getenv("XDG_DATA_HOME"), filepath.Join(".local", "share"))
	}
	return d
}

// MigrateLegacy moves what old left into d, once: the data directory's
// files, the cache's, and preferences.json into d.Config, calling moved with
// each directory or file it moved and where to. It holds the lock old
// builds took on their data directory, so it never moves files a running
// one has open, and returns ErrLegacyRunning while one runs.
//
// It moves entry by entry, renaming each, and refuses when a name already
// exists in the new directory rather than merging two copies: a move
// interrupted halfway finishes on the next launch. The data directory's
// files, such as matrix.db, its WAL and secrets.id, must arrive together,
// so failing to move them is an error. A name in both, as when an old build
// ran again after the move and started over, keeps the new copy and leaves
// the old one, which warn hears of, as do failures to move the cache,
// which can be made again.
func MigrateLegacy(old LegacyDirs, d Dirs, moved func(from, to string), warn func(error)) error {
	moveCache := func() {
		if old.Cache == "" || !isDir(old.Cache) {
			return
		}
		if err := moveEntries(old.Cache, d.Cache); err != nil {
			warn(fmt.Errorf("move the old cache: %w", err))
			return
		}
		moved(old.Cache, d.Cache)
	}
	movePreferences := func() error {
		ok, err := migratePreferences(old.Config, d.Config, old.Config != old.Data)
		if ok {
			moved(filepath.Join(old.Config, prefsFile), filepath.Join(d.Config, prefsFile))
		}
		return err
	}
	if old.Data == "" || !isDir(old.Data) {
		moveCache()
		return movePreferences()
	}
	lock, err := instance.Acquire(old.Data)
	if errors.Is(err, instance.ErrAlreadyRunning) {
		return ErrLegacyRunning
	}
	if err != nil {
		return fmt.Errorf("lock the old data directory: %w", err)
	}
	locked := true
	defer func() {
		if locked {
			_ = lock.Close()
		}
	}()

	// preferences.json first: on macOS and Windows it sits in the data
	// directory itself, which moves next.
	if err := movePreferences(); err != nil {
		return err
	}
	if err := moveEntries(old.Data, d.Data, lockFile); errors.Is(err, errBothCopies) {
		// An old build ran after the move and started over: keep the new copy, leaving the old one for the user.
		warn(fmt.Errorf("keep the old data directory: %w", err))
		return nil
	} else if err != nil {
		return fmt.Errorf("move the old data directory: %w", err)
	}
	moved(old.Data, d.Data)
	moveCache()
	locked = false
	if err := lock.Close(); err != nil {
		warn(fmt.Errorf("release the old data directory's lock: %w", err))
	}
	// Only the lock file is left; Windows removes it once it is closed.
	_ = os.Remove(filepath.Join(old.Data, lockFile))
	_ = os.Remove(old.Data)
	return nil
}

// lockFile is the lock old builds took in their data directory.
const lockFile = "instance.lock"

// errBothCopies is a name both the old and the new directory have: two copies, which are never merged.
var errBothCopies = errors.New("both directories have files")

// migratePreferences moves preferences.json from srcDir into dstDir, unless
// dstDir has one, reporting whether it did, and with removeSrc removes
// srcDir once it is empty.
func migratePreferences(srcDir, dstDir string, removeSrc bool) (bool, error) {
	if srcDir == "" {
		return false, nil
	}
	src := filepath.Join(srcDir, prefsFile)
	dst := filepath.Join(dstDir, prefsFile)
	if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if _, err := os.Stat(dst); err == nil {
		return false, nil
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return false, err
	}
	if err := moveFile(src, dst); err != nil {
		return false, fmt.Errorf("move the old preferences: %w", err)
	}
	if removeSrc {
		_ = os.Remove(srcDir)
	}
	return true, nil
}

// moveEntries renames every entry of src but skip into dst, creating dst,
// and removes src once it is empty. A name dst already has stops it before
// anything moves.
func moveEntries(src, dst string, skip ...string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !slices.Contains(skip, e.Name()) {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dst, name)); err == nil {
			return fmt.Errorf("%w: %s is in both %s and %s", errBothCopies, name, src, dst)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	for _, name := range names {
		if err := os.Rename(filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			return err
		}
	}
	if len(skip) == 0 {
		_ = os.Remove(src)
	}
	return nil
}

// moveFile renames src to dst, or copies and removes it where the two are
// on different file systems.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp, dst)
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Remove(src)
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info == nil {
		return false
	}
	return info.IsDir()
}
