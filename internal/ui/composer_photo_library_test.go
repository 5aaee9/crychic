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
	"maunium.net/go/mautrix/id"
)

func TestComposerPhotoLibraryUploadsPicked(t *testing.T) {
	a, app := newTakePhotoTestApp(t, core.Environment{OS: core.OSIOS})
	dir := t.TempDir()
	picked := func(name, mimeType string) core.File {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		return core.File{Name: name, MIME: mimeType, Path: path, Temporary: true}
	}
	app.PickMedia = func(nsgotest.MediaPick) []core.File {
		return []core.File{picked("IMG_0042.jpg", "image/jpeg"), picked("IMG_0043.mov", "video/quicktime")}
	}

	app.Press("id:composer-add")
	app.Advance(0)
	app.ChoosePopup("Photo & Video Library")
	waitUntil(t, app, "both uploads", func() bool { return a.uploads.Len() == 2 })

	if len(app.MediaPicks) != 1 {
		t.Fatalf("media picks asked for = %d, want 1", len(app.MediaPicks))
	}
	if pick := app.MediaPicks[0]; pick.Kind != core.MediaAll || pick.Limit < 2 {
		t.Fatalf("the pick is not for several photos and videos: %+v", pick)
	}
	photo, video := a.uploads.Items()[0], a.uploads.Items()[1]
	if photo.RoomID != "!photo:example.org" || photo.Filename != "IMG_0042.jpg" || photo.MIME != "image/jpeg" || !photo.IsImage || !photo.Temporary {
		t.Fatalf("unexpected photo upload: %+v", photo)
	}
	if video.RoomID != "!photo:example.org" || video.Filename != "IMG_0043.mov" || video.MIME != "video/quicktime" || video.IsImage || !video.Temporary {
		t.Fatalf("unexpected video upload: %+v", video)
	}
}

func TestComposerPhotoLibraryCancelled(t *testing.T) {
	a, app := newTakePhotoTestApp(t, core.Environment{OS: core.OSAndroid})
	app.Press("id:composer-add")
	app.Advance(0)
	app.ChoosePopup("Photo & Video Library")
	app.Settle()
	if len(app.MediaPicks) != 1 {
		t.Fatalf("media picks asked for = %d, want 1", len(app.MediaPicks))
	}
	if a.uploads.Len() != 0 {
		t.Fatalf("a cancelled pick enqueued %d uploads", a.uploads.Len())
	}
}

func TestComposerNativePollPermission(t *testing.T) {
	a, app := newTakePhotoTestApp(t, core.Environment{OS: core.OSAndroid})
	allowed := false
	a.canCreatePollFn = func(id.RoomID) bool { return allowed }
	const trigger = "id:composer-add"
	app.Press(trigger)
	if !menuItemAt(t, app.PopupMenu, "Create Poll").Disabled {
		t.Fatal("Create Poll stayed enabled without permission")
	}
	app.ClosePopup()
	allowed = true
	app.Press(trigger)
	app.ChoosePopup("Create Poll")
	app.Settle()
	app.Find("id:create-poll")
}

func TestComposerAddMenuItems(t *testing.T) {
	all := []string{"Take Photo", "Photo & Video Library", "Upload", "Create Poll"}
	for _, tc := range []struct {
		name string
		env  core.Environment
		want []string
	}{
		{"iPhone", core.Environment{OS: core.OSIOS, Camera: true}, all},
		{"Android", core.Environment{OS: core.OSAndroid, Camera: true}, all},
		{"without a camera", core.Environment{OS: core.OSAndroid}, all[1:]},
		{"desktop", core.Environment{OS: core.OSLinux, Camera: true}, all[2:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, app := newTakePhotoTestApp(t, tc.env)
			app.Press("id:composer-add")
			app.Settle()
			if tc.env.OS != core.OSLinux {
				if tc.env.OS == core.OSIOS {
					photo := menuItemAt(t, app.PopupMenu, "Photo & Video Library")
					if photo.Symbol != "photo.on.rectangle" || photo.Icon.SVG == nil {
						t.Fatal("photo command lost its system symbol or SVG fallback")
					}
				}
				if got := menuLabels(app.PopupMenu); !slices.Equal(got, tc.want) {
					t.Fatalf("native add menu = %q, want %q", got, tc.want)
				}
				return
			}
			var got []string
			for _, label := range all {
				if app.Exists("label:" + label) {
					got = append(got, label)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("add menu offers %q, want %q", got, tc.want)
			}
			slices.SortFunc(got, func(a, b string) int {
				return int(app.Find("label:"+a).Bounds().Origin.Y - app.Find("label:"+b).Bounds().Origin.Y)
			})
			if !slices.Equal(got, tc.want) {
				t.Fatalf("add menu shows %q from the top, want %q", got, tc.want)
			}
		})
	}
}
