// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !darwin || ios

package providers

import (
	"errors"

	"crychic/internal/translation"
)

// AppleTranslateAvailable reports whether Apple Translate can run on this platform.
func AppleTranslateAvailable() bool { return false }

func registerPlatformProviders(*Registry) {}

func newConfiguredAppleTranslate(id string) (translation.Provider, error) {
	return nil, &translation.Error{
		Kind:       translation.ErrorUnavailable,
		ProviderID: id,
		Err:        errors.New("Apple Translate is only available on macOS"),
	}
}
