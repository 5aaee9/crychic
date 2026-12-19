// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !windows && !darwin

package matrix

import "os"

func markDownloadedFile(*os.File) error { return nil }
