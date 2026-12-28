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
		"ios":     "libtinyasr.framework/libtinyasr",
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

func TestSearchDirsIOS(t *testing.T) {
	t.Parallel()
	dirs := searchDirs("ios", "/custom/lib", "/private/var/containers/Bundle/Application/X/Crychic.app/Crychic")
	want := []string{"/custom/lib", "/private/var/containers/Bundle/Application/X/Crychic.app/Frameworks"}
	if len(dirs) != len(want) || dirs[0] != want[0] || dirs[1] != want[1] {
		t.Fatalf("searchDirs = %q, want %q", dirs, want)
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

func TestSessionEventsApplyAndFormat(t *testing.T) {
	t.Parallel()
	raw := `[
		{"type":"partial","open":[{"text":"你","start":0.1,"end":0.2}],"tail":[{"text":"好","start":0.2,"end":0.3,"join":true}]},
		{"type":"commit","words":[{"text":"你好，","start":0.1,"end":0.4}]},
		{"type":"partial","open":[{"text":"世","start":0.5,"end":0.6,"join":true}],"tail":[{"text":"界","start":0.6,"end":0.7,"join":true}]}
	]`
	events, err := parseSessionEvents(raw)
	if err != nil {
		t.Fatalf("parseSessionEvents: %v", err)
	}
	var committed, partial []Word
	if !ApplySessionEvents(&committed, &partial, events) {
		t.Fatal("expected ApplySessionEvents to report change")
	}
	if got := FormatWords(committed); got != "你好，" {
		t.Fatalf("committed = %q, want 你好，", got)
	}
	if got := FormatSessionWords(committed, partial); got != "你好，世界" {
		t.Fatalf("full = %q, want 你好，世界", got)
	}

	replaceRaw := `[{"type":"replace","words":[{"text":"你好，","start":0.1,"end":0.4},{"text":"\n\n","join":true},{"text":"世界。","start":0.5,"end":0.8}]}]`
	replaceEvents, err := parseSessionEvents(replaceRaw)
	if err != nil {
		t.Fatalf("parseSessionEvents(replace): %v", err)
	}
	if !ApplySessionEvents(&committed, &partial, replaceEvents) {
		t.Fatal("expected replace to report change")
	}
	if len(partial) != 0 {
		t.Fatalf("partial after replace = %v, want empty", partial)
	}
	if got := FormatSessionWords(committed, partial); got != "你好，\n\n世界。" {
		t.Fatalf("replaced = %q, want paragraph text", got)
	}
}
