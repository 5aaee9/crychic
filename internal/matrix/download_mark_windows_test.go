// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsAttachmentNames(t *testing.T) {
	for _, name := range []string{"CON", "NUL.txt", "com1.pdf", "LPT9", "foo:bar", `a<>"|?*.txt`} {
		got := SanitizeFilename(name)
		if !filepath.IsLocal(got) || strings.ContainsAny(got, `<>:"|?*`) {
			t.Errorf("unsafe filename %q from %q", got, name)
		}
	}
}

func TestAttachmentInternetZone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.txt")
	for _, replace := range []bool{false, true} {
		if _, err := writeAttachment(path, strings.NewReader("hello"), replace); err != nil {
			t.Fatal(err)
		}
		zone, err := os.ReadFile(path + ":Zone.Identifier")
		if err != nil || !strings.Contains(string(zone), "ZoneId=3") {
			t.Fatalf("internet zone = %q, %v", zone, err)
		}
	}
}
