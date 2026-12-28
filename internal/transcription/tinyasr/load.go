// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package tinyasr binds the TinyASR v10 C ABI (speech recognition and spoken
// language identification) dynamically through purego.
package tinyasr

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

const (
	// EnvDir names a directory checked first when locating the TinyASR library.
	EnvDir = "CRYCHIC_TINYASR"
	// ExpectedVersion is the TinyASR C ABI version this binding requires.
	ExpectedVersion uint32 = 10
)

// ErrUnavailable reports that the TinyASR dynamic library could not be loaded.
var ErrUnavailable = errors.New("tinyasr: native library unavailable")

var (
	loadOnce sync.Once
	loadErr  error
	loadedAt string
)

// Load locates libtinyasr once, binds its C ABI symbols, and verifies its API
// version. Subsequent calls return the cached outcome.
func Load() error {
	loadOnce.Do(func() { loadErr = load() })
	return loadErr
}

// Dir returns the directory libtinyasr was loaded from, or empty when found on
// the system library search path.
func Dir() string { return loadedAt }

// FileName returns the shared library file name for goos: on iOS the binary of
// the framework the app carries.
func FileName(goos string) string {
	switch goos {
	case "ios":
		return "libtinyasr.framework/libtinyasr"
	case "darwin":
		return "libtinyasr.dylib"
	case "windows":
		return "tinyasr.dll"
	default:
		return "libtinyasr.so"
	}
}

// SearchDirs returns the ordered directories checked for the library. An empty
// entry denotes the operating system's default dynamic loader search path.
func SearchDirs() []string {
	exe, err := os.Executable()
	if err == nil {
		if realPath, err := filepath.EvalSymlinks(exe); err == nil {
			exe = realPath
		}
	}
	return searchDirs(runtime.GOOS, os.Getenv(EnvDir), exe)
}

func searchDirs(goos, envDir, exe string) []string {
	var out []string
	add := func(dir string) {
		for _, seen := range out {
			if seen == dir {
				return
			}
		}
		out = append(out, dir)
	}
	if envDir != "" {
		add(envDir)
	}
	if goos == "ios" {
		// An iOS app's executable is at its bundle's root, beside its
		// Frameworks, and loads no library from elsewhere.
		if exe != "" {
			add(filepath.Join(filepath.Dir(exe), "Frameworks"))
		}
		return out
	}
	if exe != "" {
		bin := filepath.Dir(exe)
		if goos == "darwin" {
			add(filepath.Join(filepath.Dir(bin), "Frameworks"))
		}
		add(bin)
	}
	add("")
	return out
}

func libPath(goos, dir string) string {
	name := FileName(goos)
	if dir == "" {
		return name
	}
	return filepath.Join(dir, name)
}

func load() error {
	var tried []string
	for _, dir := range SearchDirs() {
		path := libPath(runtime.GOOS, dir)
		h, err := dlopen(path)
		if err != nil {
			where := dir
			if where == "" {
				where = "system search path"
			}
			tried = append(tried, fmt.Sprintf("%s: %v", where, err))
			continue
		}
		if err := bind(h); err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if got := fnTinyasrVersion(); got != ExpectedVersion {
			return fmt.Errorf("%w: library API version %d, need %d", ErrUnavailable, got, ExpectedVersion)
		}
		loadedAt = dir
		return nil
	}
	return fmt.Errorf("%w (set %s to its directory): %s", ErrUnavailable, EnvDir, strings.Join(tried, "; "))
}

type symSpec struct {
	name string
	fn   any
}

func bind(h uintptr) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("bind panic: %v", r)
		}
	}()
	for _, s := range symbols {
		addr, err := dlsym(h, s.name)
		if err != nil {
			return fmt.Errorf("missing symbol %s: %w", s.name, err)
		}
		purego.RegisterFunc(s.fn, addr)
	}
	return nil
}

// Version returns the loaded library's C ABI version, or 0 if not loaded.
func Version() uint32 {
	if err := Load(); err != nil {
		return 0
	}
	return fnTinyasrVersion()
}
