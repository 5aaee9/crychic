// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newMobileFileTestApp(t *testing.T) (*App, *nsgotest.App, config.Dirs) {
	t.Helper()
	dirs := config.Dirs{
		Config: t.TempDir(),
		Data:   t.TempDir(),
		Cache:  t.TempDir(),
		Logs:   t.TempDir(),
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.RebuildSpacesLocked()
	})
	a := NewApp(dirs, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 720), nsgotest.Environment(mobileTestEnv()))
	app.Settle()
	return a, app, dirs
}

func TestMobileDownloadsStayInAppCacheAndShare(t *testing.T) {
	a, app, dirs := newMobileFileTestApp(t)
	wantDir := filepath.Join(dirs.Cache, "downloads")
	if got := a.downloadsDir(); got != wantDir {
		t.Fatalf("downloadsDir() = %q, want %q", got, wantDir)
	}

	var gotDir string
	item := a.makeDownloadItem("!r:example.org", "note.txt", "text/plain")
	item.MXC = "mxc://example.org/note"
	app.Post(func() {
		a.runDownload(item, func(_ context.Context, dir string, _ func(int64, int64)) (string, error) {
			gotDir = dir
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			path := filepath.Join(dir, "note.txt")
			return path, os.WriteFile(path, []byte("hello"), 0o600)
		})
	})
	waitUntil(t, app, "mobile download", func() bool {
		list := a.downloads.Items()
		return len(list) == 1 && list[0].Status == downloadDone
	})
	if gotDir != wantDir {
		t.Fatalf("download saved into %q, want app cache %q", gotDir, wantDir)
	}
	source := filepath.Join(wantDir, "note.txt")
	if data, err := os.ReadFile(source); err != nil || string(data) != "hello" {
		t.Fatalf("downloaded file = %q, %v", data, err)
	}

	app.Post(func() { a.downloadsOpen.Set(true) })
	app.Settle()
	if app.Exists("label:Show in folder") {
		t.Fatal("mobile downloads row offers Show in folder")
	}
	app.Press("label:Share")
	app.Settle()
	if len(app.Shares) != 1 {
		t.Fatalf("shares = %+v, want one", app.Shares)
	}
	share := app.Shares[0]
	if len(share.Files) != 1 || share.Files[0].Path != source || share.Files[0].Name != "note.txt" || share.Files[0].MIME != "text/plain" {
		t.Fatalf("shared files = %+v", share.Files)
	}

	savedPath := filepath.Join(t.TempDir(), "exported.txt")
	app.SaveFile = func(r nsgotest.FileSave) string {
		if r.Path != source || r.Name != "note.txt" || r.MIME != "text/plain" {
			t.Errorf("save request = %+v", r)
		}
		return savedPath
	}
	app.Post(func() {
		list := a.downloads.Items()
		a.saveDownloadAs(a.rootCx, list[0])
	})
	app.Settle()
	if len(app.Saves) != 1 || app.Saves[0].Path != source || app.Saves[0].Name != "note.txt" {
		t.Fatalf("saves = %+v", app.Saves)
	}
	if data, err := os.ReadFile(savedPath); err != nil || string(data) != "hello" {
		t.Fatalf("saved file = %q, %v", data, err)
	}
}

func TestMobileLightboxSavesImageToPhotoLibrary(t *testing.T) {
	a, app, _ := newMobileFileTestApp(t)
	app.SaveFile = func(r nsgotest.FileSave) string {
		if !r.Photo || r.Name != "photo.png" || r.MIME != "image/png" || string(r.Data) != "png" {
			t.Errorf("photo save request = %+v", r)
		}
		return "content://media/external/images/media/42"
	}
	app.Post(func() {
		a.lightbox.Set(&lightboxTarget{
			Data:     []byte("png"),
			MIME:     "image/png",
			Filename: "photo.png",
		})
	})
	app.Settle()
	app.Press(`label:"Save image"`)
	app.Settle()
	if len(app.Saves) != 1 || !app.Saves[0].Photo {
		t.Fatalf("saves = %+v, want one photo save", app.Saves)
	}
	app.Find(`text:"Saved photo.png"`)
	if got := savedToastName("", "photo.png"); got != "photo.png" {
		t.Fatalf("savedToastName(empty) = %q, want photo.png", got)
	}
}

func TestMobileImagePickerUsesPhotoPickerAndStagesFile(t *testing.T) {
	a, app, _ := newMobileFileTestApp(t)
	app.PickImages = func(r nsgotest.ImagePick) []core.PickedFile {
		if r.Limit != 1 {
			t.Errorf("image pick limit = %d, want 1", r.Limit)
		}
		return []core.PickedFile{{Name: "avatar.png", MIME: "image/png", Data: []byte("pngbytes")}}
	}
	var picked []core.File
	var pickErr error
	app.Post(func() {
		pickImageFiles(a.rootCx, "Choose", "Select", func(files []core.File, err error) {
			picked, pickErr = files, err
		})
	})
	app.Settle()
	if len(app.Picks) != 1 || len(app.FilePicks) != 0 {
		t.Fatalf("picks = %+v, file picks = %+v; want photo picker only", app.Picks, app.FilePicks)
	}
	if pickErr != nil || len(picked) != 1 {
		t.Fatalf("picked = %+v, err = %v", picked, pickErr)
	}
	f := picked[0]
	t.Cleanup(func() { removePickedFile(f) })
	if !f.Temporary || f.Name != "avatar.png" || f.MIME != "image/png" || f.Path == "" {
		t.Fatalf("picked file = %+v", f)
	}
	if data, err := os.ReadFile(f.Path); err != nil || string(data) != "pngbytes" {
		t.Fatalf("staged image = %q, %v", data, err)
	}
	removePickedFile(f)
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatalf("temporary image still exists: %v", err)
	}

	for _, tc := range []struct {
		name    string
		picked  []core.PickedFile
		wantErr string
	}{
		{name: "cancel", picked: nil, wantErr: ""},
		{name: "too_large", picked: []core.PickedFile{{Name: "big.png", TooLarge: 100}}, wantErr: "Image is too large"},
		{name: "empty_data", picked: []core.PickedFile{{Name: "broken.png"}}, wantErr: "Could not read the selected image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app, _ := newMobileFileTestApp(t)
			app.PickImages = func(nsgotest.ImagePick) []core.PickedFile { return tc.picked }
			var files []core.File
			var err error
			app.Post(func() {
				pickImageFiles(a.rootCx, "Choose", "Select", func(f []core.File, e error) {
					files, err = f, e
				})
			})
			app.Settle()
			if len(files) != 0 {
				t.Fatalf("files = %+v, want none", files)
			}
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}

func TestMobileAttachmentMenuOffersShareAndOpen(t *testing.T) {
	a, app, _ := newMobileFileTestApp(t)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	msg := &state.Message{MediaMXC: "mxc://example.org/note", MediaFilename: "note.txt", MediaMime: "text/plain"}
	app.Post(func() {
		a.downloads.Set(downloadItem{
			MXC:      msg.MediaMXC,
			Filename: "note.txt",
			MIME:     "text/plain",
			Path:     path,
			Status:   downloadDone,
			Openable: true,
		})
		download, _, open, share := a.attachmentMenuActions(func() *state.Message { return msg })
		if !share.When() {
			t.Error("mobile attachment menu hides Share")
		}
		if got := share.Label(a.rootCx); got != "Share" {
			t.Errorf("share label = %q, want Share", got)
		}
		if open.When() {
			t.Error("mobile saved attachment menu repeats Open in Another App")
		}
		if !download.When() {
			t.Error("mobile saved attachment menu hides Download")
		}
		if got := download.Label(a.rootCx); got != "Open in Another App" {
			t.Errorf("saved download label = %q, want Open in Another App", got)
		}

		a.downloads.Set(downloadItem{
			MXC:      msg.MediaMXC,
			Filename: "note.txt",
			MIME:     "text/plain",
			Path:     path,
			Status:   downloadDone,
			Openable: false,
		})
		download, _, open, share = a.attachmentMenuActions(func() *state.Message { return msg })
		if open.When() {
			t.Error("non-openable attachment menu offers Open")
		}
		if share.When() {
			t.Error("non-openable saved attachment menu repeats Share")
		}
		if got := download.Label(a.rootCx); got != "Share" {
			t.Errorf("saved non-openable download label = %q, want Share", got)
		}
	})
	app.Settle()
}
