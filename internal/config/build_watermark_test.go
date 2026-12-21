// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"crychic/internal/dbguard"
)

func TestBuildWatermarkCheckAndAdvance(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	// Empty data directory passes without creating files.
	if err := CheckBuildWatermark(ctx, dir, "2027.101.0", "0.2.0"); err != nil {
		t.Fatalf("empty dir check = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, buildWatermarkFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("CheckBuildWatermark created watermark file: %v", err)
	}

	db := openTestDB(t, dir)
	if err := AdvanceBuildWatermark(ctx, dir, db, "2027.105.93005", "0.3.0-beta.1"); err != nil {
		t.Fatalf("AdvanceBuildWatermark = %v", err)
	}

	// Equal and newer builds pass.
	if err := CheckBuildWatermark(ctx, dir, "2027.105.93005", "0.3.0-beta.1"); err != nil {
		t.Fatalf("equal build rejected: %v", err)
	}
	if err := CheckBuildWatermark(ctx, dir, "2027.105.93006", "canary-20270105.093006-abc1234"); err != nil {
		t.Fatalf("newer build rejected: %v", err)
	}

	// Older build is rejected with AppDowngradeError.
	err := CheckBuildWatermark(ctx, dir, "2027.101.0", "0.2.0")
	var dg *dbguard.AppDowngradeError
	if !errors.Is(err, dbguard.ErrAppDowngrade) || !errors.As(err, &dg) {
		t.Fatalf("older build err = %v, want AppDowngradeError", err)
	}
	if dg.RecordedBuild != "2027.105.93005" || dg.RecordedVersion != "0.3.0-beta.1" || dg.CurrentBuild != "2027.101.0" {
		t.Fatalf("unexpected AppDowngradeError: %+v", dg)
	}

	// Development builds skip watermark blocking and never alter stored watermark.
	for _, dev := range []string{"", "0", "0.0.0"} {
		if err := CheckBuildWatermark(ctx, dir, dev, "canary-dev"); err != nil {
			t.Fatalf("dev build %q rejected: %v", dev, err)
		}
		if err := AdvanceBuildWatermark(ctx, dir, db, dev, "canary-dev"); err != nil {
			t.Fatalf("dev advance %q failed: %v", dev, err)
		}
	}
	got, ok, err := db.BuildWatermark(ctx)
	if err != nil || !ok || got.Build != "2027.105.93005" {
		t.Fatalf("db watermark changed by dev build: %+v, ok=%v, err=%v", got, ok, err)
	}
}

func TestBuildWatermarkUsesHigherOfFileAndDB(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := openTestDB(t, dir)

	if err := AdvanceBuildWatermark(ctx, dir, db, "2027.105.93005", "0.3.0-beta.1"); err != nil {
		t.Fatal(err)
	}

	// Deleting the standalone file still blocks via settings.db.
	if err := os.Remove(filepath.Join(dir, buildWatermarkFile)); err != nil {
		t.Fatal(err)
	}
	if err := CheckBuildWatermark(ctx, dir, "2027.101.0", "0.2.0"); !errors.Is(err, dbguard.ErrAppDowngrade) {
		t.Fatalf("missing file fallback to db: err = %v, want ErrAppDowngrade", err)
	}

	// Advancing with a newer file repairs both stores monotonically.
	if err := writeWatermarkFile(dir, BuildWatermark{Build: "2027.210.0", Version: "0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := CheckBuildWatermark(ctx, dir, "2027.105.93006", "canary"); !errors.Is(err, dbguard.ErrAppDowngrade) {
		t.Fatalf("higher file watermark ignored: err = %v, want ErrAppDowngrade", err)
	}

	// Advancing with an older build never lowers the recorded watermark.
	if err := AdvanceBuildWatermark(ctx, dir, db, "2027.105.93006", "canary"); err != nil {
		t.Fatal(err)
	}
	gotDB, ok, err := db.BuildWatermark(ctx)
	if err != nil || !ok || gotDB.Build != "2027.210.0" {
		t.Fatalf("db watermark not synced to higher file: %+v, ok=%v, err=%v", gotDB, ok, err)
	}
	gotFile, ok, err := readWatermarkFile(dir)
	if err != nil || !ok || gotFile.Build != "2027.210.0" {
		t.Fatalf("file watermark lowered: %+v, ok=%v, err=%v", gotFile, ok, err)
	}
}

func TestBuildWatermarkNotCreatedWhenNotAdvanced(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := openTestDB(t, dir)

	// Opening settings.db alone (e.g. startup fails before LoadLocal succeeds)
	// must not record a watermark.
	if _, ok, err := db.BuildWatermark(ctx); err != nil || ok {
		t.Fatalf("unexpected watermark before advance: ok=%v err=%v", ok, err)
	}
	if _, ok, err := readWatermarkFile(dir); err != nil || ok {
		t.Fatalf("unexpected file watermark before advance: ok=%v err=%v", ok, err)
	}
}
