// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !android && !ios

package main

// isMobileTarget reports whether this build targets a mobile platform,
// where desktop window, tray, update and signal handling do not apply.
const isMobileTarget = false
