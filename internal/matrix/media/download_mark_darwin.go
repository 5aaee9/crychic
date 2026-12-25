// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin && !ios

package media

import (
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func markDownloadedFile(f *os.File) error {
	value := fmt.Sprintf("0083;%x;Crychic;", time.Now().Unix())
	return unix.Fsetxattr(int(f.Fd()), "com.apple.quarantine", []byte(value), 0)
}
