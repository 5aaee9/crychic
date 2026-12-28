// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !ios

package hicli

// Registers a driver that Crychic does not open its databases with. iOS builds
// would compile SQLite's C code for it, which takes Apple's SDK.
import _ "go.mau.fi/util/dbutil/litestream"
