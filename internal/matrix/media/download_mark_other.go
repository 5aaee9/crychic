// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows && (!darwin || ios)

package media

import "os"

func markDownloadedFile(*os.File) error { return nil }
