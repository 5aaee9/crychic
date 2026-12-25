// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !ios

package config

// ExcludeFromBackup does nothing: Android's manifest turns backups off, and
// desktop systems leave the choice to the user.
func ExcludeFromBackup(Dirs) error { return nil }
