// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !linux || android

package nativecomponents

// Probe returns no component checks where Crychic has none.
func Probe(string) []Component { return nil }
