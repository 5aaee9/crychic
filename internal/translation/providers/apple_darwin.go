// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin

package providers

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"

	"crychic/internal/translation"
)

const (
	appleTranslateHelperName = "crychic-apple-translate"
	appleTranslateHelperEnv  = "CRYCHIC_APPLE_TRANSLATE_HELPER"
	appleTranslateMinMacOS   = 15
)

// AppleTranslateAvailable reports whether this Mac meets the OS version
// requirement and bundles the Apple Translate helper binary.
func AppleTranslateAvailable() bool {
	return defaultAppleTranslateConfig().unavailableErr == nil
}

// NewAppleTranslate creates a provider backed by the macOS Translation helper.
func NewAppleTranslate() translation.Provider {
	return newAppleTranslate(AppleTranslateID, defaultAppleTranslateConfig())
}

func registerPlatformProviders(registry *Registry) {
	if AppleTranslateAvailable() {
		registry.providers[AppleTranslateID] = NewAppleTranslate()
	}
}

func newConfiguredAppleTranslate(id string) (translation.Provider, error) {
	return newAppleTranslate(id, defaultAppleTranslateConfig()), nil
}

func defaultAppleTranslateConfig() appleTranslateConfig {
	version, _ := syscall.Sysctl("kern.osproductversion")
	if parseMacOSMajor(version) < appleTranslateMinMacOS {
		return appleTranslateConfig{
			unavailableErr: errors.New("Apple Translate requires macOS 15 or later"),
		}
	}
	helperPath := resolveAppleHelperPath()
	if helperPath == "" {
		return appleTranslateConfig{
			unavailableErr: errors.New("Apple Translate helper binary is not installed"),
		}
	}
	return appleTranslateConfig{helperPath: helperPath}
}

func resolveAppleHelperPath() string {
	if override := os.Getenv(appleTranslateHelperEnv); override != "" {
		if isExecutableFile(override) {
			return override
		}
		return ""
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	candidate := filepath.Join(filepath.Dir(exe), "..", "Helpers", appleTranslateHelperName)
	if isExecutableFile(candidate) {
		return candidate
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}
