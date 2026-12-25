// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin && !ios

package media

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestAttachmentQuarantine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.txt")
	for _, replace := range []bool{false, true} {
		if _, err := writeAttachment(path, strings.NewReader("hello"), replace); err != nil {
			t.Fatal(err)
		}
		if n, err := unix.Getxattr(path, "com.apple.quarantine", nil); err != nil || n == 0 {
			t.Fatalf("quarantine attribute size = %d, %v", n, err)
		}
	}
}
