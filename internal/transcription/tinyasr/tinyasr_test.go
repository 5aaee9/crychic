// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tinyasr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileName(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"linux":   "libtinyasr.so",
		"android": "libtinyasr.so",
		"darwin":  "libtinyasr.dylib",
		"windows": "tinyasr.dll",
	}
	for goos, want := range cases {
		if got := FileName(goos); got != want {
			t.Errorf("FileName(%q) = %q, want %q", goos, got, want)
		}
	}
}

func TestSearchDirs(t *testing.T) {
	t.Parallel()
	dirs := searchDirs("darwin", "/custom/lib", "/Applications/Crychic.app/Contents/MacOS/crychic")
	want := []string{
		"/custom/lib",
		"/Applications/Crychic.app/Contents/Frameworks",
		"/Applications/Crychic.app/Contents/MacOS",
		"",
	}
	if len(dirs) != len(want) {
		t.Fatalf("searchDirs = %v, want %v", dirs, want)
	}
	for i := range want {
		if dirs[i] != want[i] {
			t.Errorf("searchDirs[%d] = %q, want %q", i, dirs[i], want[i])
		}
	}
}

func TestFormatWords(t *testing.T) {
	t.Parallel()
	words := []Word{
		{Text: "Hello,", Start: 0.1, End: 0.4},
		{Text: "world!", Start: 0.5, End: 0.9},
		{Text: "\n\n", Join: true},
		{Text: "今", Start: 1.0, End: 1.1},
		{Text: "天", Start: 1.1, End: 1.2, Join: true},
		{Text: "好。", Start: 1.2, End: 1.4, Join: true},
	}
	got := FormatWords(words)
	want := "Hello, world!\n\n今天好。"
	if got != want {
		t.Fatalf("FormatWords = %q, want %q", got, want)
	}
}

func TestNativeLibraryVersionAndErrorHandling(t *testing.T) {
	if err := Load(); err != nil {
		if os.Getenv(EnvDir) != "" {
			t.Fatalf("Load with %s=%q failed: %v", EnvDir, os.Getenv(EnvDir), err)
		}
		t.Skipf("libtinyasr not present in test environment: %v", err)
	}
	if got := Version(); got != ExpectedVersion {
		t.Fatalf("Version() = %d, want %d", got, ExpectedVersion)
	}

	// Verify corrupted files return a clean Go error rather than crashing.
	tmp := t.TempDir()
	badASR := filepath.Join(tmp, "bad.tzf")
	badVAD := filepath.Join(tmp, "bad.onnx")
	if err := os.WriteFile(badASR, []byte("not-a-tzf"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badVAD, []byte("not-an-onnx"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadModel(badASR, badVAD); err == nil {
		t.Fatal("LoadModel accepted invalid files, want error")
	}
	if _, err := LoadLID(badASR, ""); err == nil {
		t.Fatal("LoadLID accepted invalid file, want error")
	}
}
