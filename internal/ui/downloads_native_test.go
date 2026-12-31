// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestNativeDownloadMenuTracksStatus(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless popup menu")
	}
	a, app := newMutualRoomsUITestApp(t, "en-US")
	app.SetEnvironment(core.Environment{OS: core.OSWindows, Idiom: core.IdiomDesktop, Locale: "en-US"})
	it := a.makeDownloadItem("!r1:example.org", "film.mkv", "video/x-matroska")
	it.MXC, it.Total = "mxc://example.org/film", 100
	key := it.key()
	app.Post(func() {
		a.downloadsOpen.Set(true)
		a.runDownloadJob(new(blockingDownload).job(it))
	})
	waitUntil(t, app, "download progress", func() bool { return transferRow(a, key).Downloaded == 40 })
	const row = "text:film.mkv"
	app.RightClick(row)
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, []string{"Pause", "Cancel", "Copy File Name"}) {
		t.Fatalf("active menu = %q", got)
	}
	app.ChoosePopup("Pause")
	app.Settle()
	if transferRow(a, key).Status != downloadPaused {
		t.Fatal("Pause did not pause the transfer")
	}
	app.RightClick(row)
	menuItemAt(t, app.PopupMenu, "Resume")
	a.cancelTransfer(key)
	app.Settle()
	app.ChoosePopup("Remove from List")
	app.Settle()
	if cur, ok := a.downloads.Get(key); !ok || cur.Status != downloadCancelled {
		t.Fatal("the stale paused menu removed the cancelled transfer")
	}
	app.RightClick(row)
	menuItemAt(t, app.PopupMenu, "Retry")
	app.ChoosePopup("Remove from List")
	app.Settle()
	if _, ok := a.downloads.Get(key); ok {
		t.Fatal("fresh menu did not remove the transfer")
	}
}

func TestNativeDownloadMenuKeepsFileIdentity(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless popup menu")
	}
	a, app := newMutualRoomsUITestApp(t, "en-US")
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"})
	it := a.makeDownloadItem("!r1:example.org", "notes.txt", "text/plain")
	savedFile := func() string {
		t.Helper()
		path := filepath.Join(t.TempDir(), it.Filename)
		if err := os.WriteFile(path, []byte("notes"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	it.MXC, it.Status, it.Path = "mxc://example.org/notes", downloadDone, savedFile()
	a.downloads.Set(it)
	a.downloadsOpen.Set(true)
	app.Settle()
	app.RightClick("text:notes.txt")
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, []string{"Show in Folder", "Copy File Name", "Remove from List", "Move to Trash"}) {
		t.Fatalf("saved menu = %q", got)
	}
	it.Path = savedFile()
	a.downloads.Set(it)
	app.Settle()
	app.ChoosePopup("Move to Trash")
	app.Settle()
	if cur, ok := a.downloads.Get(it.key()); !ok || cur.Path != it.Path || len(app.TrashedFiles) != 0 {
		t.Fatalf("stale menu changed the transfer: row = %+v, trashed = %v", cur, app.TrashedFiles)
	}
	app.RightClick("text:notes.txt")
	app.ChoosePopup("Move to Trash")
	waitUntil(t, app, "replacement trashed", func() bool { return a.downloads.Len() == 0 })
	if !slices.Equal(app.TrashedFiles, []string{it.Path}) {
		t.Fatalf("trashed %v, want %s", app.TrashedFiles, it.Path)
	}
}

func TestIOSDownloadContextMenu(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks the headless popup menu")
	}
	a, app, dirs := newMobileFileTestApp(t)
	app.SetEnvironment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en-US"})
	it := a.makeDownloadItem("!r:example.org", "note.txt", "text/plain")
	it.MXC, it.Status, it.Path = "mxc://example.org/note", downloadDone, filepath.Join(dirs.Cache, "note.txt")
	if err := os.WriteFile(it.Path, []byte("note"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.downloads.Set(it)
	a.downloadsOpen.Set(true)
	app.Settle()
	app.LongPress("text:note.txt")
	if got := menuLabels(app.PopupMenu); !slices.Equal(got, []string{"Share", "Save As…", "Copy File Name", "Remove from List", "Delete File"}) {
		t.Fatalf("iOS saved menu = %q", got)
	}
	app.ChoosePopup("Share")
	app.Settle()
	if len(app.Shares) != 1 || len(app.Shares[0].Files) != 1 || app.Shares[0].Files[0].Path != it.Path {
		t.Fatalf("shared = %+v, want %q", app.Shares, it.Path)
	}
}
