// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImagePackDownloadRunsAfterDialogCloses(t *testing.T) {
	a, _, driver := newInviteTestApp(t, 1024, 740, nil)
	destination := filepath.Join(t.TempDir(), "cats.zip")
	release := make(chan struct{})
	item := a.makeDownloadItem("!cats:example.org", "cats.zip", "application/zip")
	item.ExportKey = "cats"
	var savedTo string
	driver.Post(func() {
		a.downloadsOpen.Set(true)
		a.runDownload(item, func(_ context.Context, dir string, progress func(int64, int64)) (string, error) {
			savedTo = dir
			progress(1, 2)
			<-release
			return destination, os.WriteFile(destination, []byte("archive"), 0600)
		})
	})
	waitUntil(t, driver, "export progress", func() bool { return driver.Exists("text:Exporting… 50%") })
	driver.Post(func() { a.downloadsOpen.Set(false) })
	driver.Settle()
	close(release)
	waitUntil(t, driver, "archive completed", func() bool { list := a.downloads.Items(); return len(list) == 1 && list[0].Status == downloadDone })
	if got := a.downloads.Items()[0].Path; got != destination {
		t.Fatalf("saved path %q", got)
	}
	// The export saves into the Downloads folder the system names, the test's own.
	if filepath.Base(savedTo) != "Downloads" || !filepath.IsAbs(savedTo) {
		t.Fatalf("saved into %q, want the system's Downloads folder", savedTo)
	}
}

func TestSanitizeExportFilename(t *testing.T) {
	for _, test := range []struct{ name, want string }{
		{"MyGO!!!!! 表情包", "MyGO!!!!! 表情包"},
		{"../../a\\b:c*?", "_.._a_b_c__"},
		{" \x00. ", "sticker-pack"},
		{"cats...  ", "cats"},
		{"con.notes", "_con.notes"},
		{"COM10", "COM10"},
		{strings.Repeat("猫", 41), strings.Repeat("猫", 40)},
	} {
		if got := sanitizeExportFilename(test.name, "sticker-pack"); got != test.want {
			t.Errorf("name %q: got %q, want %q", test.name, got, test.want)
		}
	}
}
