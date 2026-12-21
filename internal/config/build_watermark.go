// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/liustack/sqlite"

	"crychic/internal/dbguard"
)

const buildWatermarkFile = "min-build"

// BuildWatermark records the highest release build that has successfully
// opened a data directory.
type BuildWatermark struct {
	Build     string `json:"build"`
	Version   string `json:"version,omitempty"`
	UpdatedAt int64  `json:"updated_at,omitempty"`
}

type watermarkSource struct {
	mark   BuildWatermark
	parsed dbguard.BuildVersion
	source string
}

// CheckBuildWatermark verifies in read-only mode that currentBuild is not
// older than the highest build recorded in dataDir (either in the standalone
// watermark file or in settings.db). Development builds ("", "0", or "0.0.0")
// skip the app build watermark check; SQLite schema guards still apply.
func CheckBuildWatermark(ctx context.Context, dataDir, currentBuild, currentVersion string) error {
	if dataDir == "" || dbguard.IsDevelopmentBuild(currentBuild) {
		return nil
	}
	cur, err := dbguard.ParseBuild(currentBuild)
	if err != nil {
		return fmt.Errorf("invalid current build %q: %w", currentBuild, err)
	}
	highest, found, err := readHighestWatermark(ctx, dataDir)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if dbguard.CompareBuilds(cur, highest.parsed) < 0 {
		return &dbguard.AppDowngradeError{
			CurrentBuild:    cur.Raw,
			CurrentVersion:  strings.TrimSpace(currentVersion),
			RecordedBuild:   highest.mark.Build,
			RecordedVersion: highest.mark.Version,
			Source:          highest.source,
		}
	}
	return nil
}

// AdvanceBuildWatermark monotonically advances the data directory's build
// high-water mark in both settings.db and the standalone watermark file.
// Callers invoke this only after startup succeeds. Development builds
// ("", "0", or "0.0.0") are ignored and never alter stored watermarks.
func AdvanceBuildWatermark(ctx context.Context, dataDir string, db *SettingsDB, currentBuild, currentVersion string) error {
	if dataDir == "" || dbguard.IsDevelopmentBuild(currentBuild) {
		return nil
	}
	cur, err := dbguard.ParseBuild(currentBuild)
	if err != nil {
		return fmt.Errorf("invalid current build %q: %w", currentBuild, err)
	}
	fileMark, fileFound, err := readWatermarkFile(dataDir)
	if err != nil {
		return err
	}
	var dbMark BuildWatermark
	var dbFound bool
	if db != nil {
		dbMark, dbFound, err = db.BuildWatermark(ctx)
		if err != nil {
			return err
		}
	}
	target := BuildWatermark{
		Build:     cur.Raw,
		Version:   strings.TrimSpace(currentVersion),
		UpdatedAt: time.Now().UnixMilli(),
	}
	targetParsed := cur
	for _, cand := range []struct {
		mark  BuildWatermark
		found bool
	}{{fileMark, fileFound}, {dbMark, dbFound}} {
		if !cand.found {
			continue
		}
		parsed, err := dbguard.ParseBuild(cand.mark.Build)
		if err != nil {
			return err
		}
		if dbguard.CompareBuilds(parsed, targetParsed) > 0 {
			target = cand.mark
			targetParsed = parsed
		}
	}
	var errs []error
	if db != nil {
		needDB := !dbFound || dbMark.Build != target.Build || (target.Version != "" && dbMark.Version != target.Version)
		if needDB {
			if err := db.SaveBuildWatermark(ctx, target); err != nil {
				errs = append(errs, err)
			}
		}
	}
	needFile := !fileFound || fileMark.Build != target.Build || (target.Version != "" && fileMark.Version != target.Version)
	if needFile {
		if err := writeWatermarkFile(dataDir, target); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// BuildWatermark reads the recorded high-water mark from settings.db.
func (d *SettingsDB) BuildWatermark(ctx context.Context) (BuildWatermark, bool, error) {
	if d == nil {
		return BuildWatermark{}, false, nil
	}
	var m BuildWatermark
	err := d.db.QueryRow(ctx, `SELECT min_build, version, updated_at FROM app_state WHERE id = 1`).Scan(&m.Build, &m.Version, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BuildWatermark{}, false, nil
	}
	if err != nil {
		return BuildWatermark{}, false, err
	}
	m.Build = strings.TrimSpace(m.Build)
	m.Version = strings.TrimSpace(m.Version)
	if dbguard.IsDevelopmentBuild(m.Build) {
		return BuildWatermark{}, false, nil
	}
	return m, true, nil
}

// SaveBuildWatermark writes the build high-water mark to settings.db.
func (d *SettingsDB) SaveBuildWatermark(ctx context.Context, m BuildWatermark) error {
	if d == nil {
		return nil
	}
	_, err := d.db.Exec(ctx, `
		INSERT INTO app_state (id, min_build, version, updated_at) VALUES (1, $1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET min_build = excluded.min_build, version = excluded.version, updated_at = excluded.updated_at
	`, strings.TrimSpace(m.Build), strings.TrimSpace(m.Version), m.UpdatedAt)
	return err
}

func readHighestWatermark(ctx context.Context, dataDir string) (watermarkSource, bool, error) {
	var best watermarkSource
	var found bool
	consider := func(m BuildWatermark, src string) error {
		parsed, err := dbguard.ParseBuild(m.Build)
		if err != nil {
			return fmt.Errorf("read build watermark from %s: %w", src, err)
		}
		m.Build = parsed.Raw
		m.Version = strings.TrimSpace(m.Version)
		if !found || dbguard.CompareBuilds(parsed, best.parsed) > 0 {
			best = watermarkSource{mark: m, parsed: parsed, source: src}
			found = true
		}
		return nil
	}

	if fileMark, ok, err := readWatermarkFile(dataDir); err != nil {
		return watermarkSource{}, false, err
	} else if ok {
		if err := consider(fileMark, filepath.Join(dataDir, buildWatermarkFile)); err != nil {
			return watermarkSource{}, false, err
		}
	}
	if dbMark, ok, err := readWatermarkFromSettingsDB(ctx, dataDir); err != nil {
		return watermarkSource{}, false, err
	} else if ok {
		if err := consider(dbMark, filepath.Join(dataDir, settingsDBFile)); err != nil {
			return watermarkSource{}, false, err
		}
	}
	return best, found, nil
}

func readWatermarkFile(dataDir string) (BuildWatermark, bool, error) {
	path := filepath.Join(dataDir, buildWatermarkFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return BuildWatermark{}, false, nil
	}
	if err != nil {
		return BuildWatermark{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return BuildWatermark{}, false, nil
	}
	var m BuildWatermark
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return BuildWatermark{}, false, fmt.Errorf("parse %s: %w", path, err)
	}
	m.Build = strings.TrimSpace(m.Build)
	m.Version = strings.TrimSpace(m.Version)
	if dbguard.IsDevelopmentBuild(m.Build) {
		return BuildWatermark{}, false, nil
	}
	return m, true, nil
}

func writeWatermarkFile(dataDir string, m BuildWatermark) error {
	path := filepath.Join(dataDir, buildWatermarkFile)
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, buildWatermarkFile+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func readWatermarkFromSettingsDB(ctx context.Context, dataDir string) (BuildWatermark, bool, error) {
	path := filepath.Join(dataDir, settingsDBFile)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return BuildWatermark{}, false, nil
	}
	if err != nil {
		return BuildWatermark{}, false, err
	}
	if info.Size() == 0 {
		return BuildWatermark{}, false, nil
	}
	raw, err := sqlite.Open(dbguard.FileURI(path, "mode=ro&_pragma=query_only(ON)&_pragma=busy_timeout(5000)"))
	if err != nil {
		return BuildWatermark{}, false, fmt.Errorf("inspect %s: %w", path, err)
	}
	defer func() { _ = raw.Close() }()
	var exists bool
	if err := raw.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND tbl_name='app_state')").Scan(&exists); err != nil {
		return BuildWatermark{}, false, fmt.Errorf("check app_state in %s: %w", path, err)
	}
	if !exists {
		return BuildWatermark{}, false, nil
	}
	var m BuildWatermark
	err = raw.QueryRowContext(ctx, `SELECT min_build, version, updated_at FROM app_state WHERE id = 1`).Scan(&m.Build, &m.Version, &m.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return BuildWatermark{}, false, nil
	}
	if err != nil {
		return BuildWatermark{}, false, fmt.Errorf("read app_state in %s: %w", path, err)
	}
	m.Build = strings.TrimSpace(m.Build)
	m.Version = strings.TrimSpace(m.Version)
	if dbguard.IsDevelopmentBuild(m.Build) {
		return BuildWatermark{}, false, nil
	}
	return m, true, nil
}
