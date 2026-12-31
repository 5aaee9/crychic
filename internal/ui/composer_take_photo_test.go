// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newTakePhotoTestApp(t *testing.T, env core.Environment) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!photo:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PhotoRoom"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	env.Locale = "en-US"
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 820), nsgotest.Environment(env))
	app.Advance(0)
	if a.isSinglePane() {
		a.activePane.Set(paneChat)
		app.Advance(0)
	}
	app.Settle()
	return a, app
}

func TestComposerTakePhotoUploadsPhoto(t *testing.T) {
	a, app := newTakePhotoTestApp(t, core.Environment{OS: core.OSAndroid, Camera: true})
	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F', 0, 0xff, 0xd9}
	app.TakePhoto = func(nsgotest.ImagePick) (*core.PickedFile, error) {
		return &core.PickedFile{Name: "IMG_0042.jpg", MIME: "image/jpeg", Data: jpeg}, nil
	}

	app.Press("id:composer-add")
	app.Advance(0)
	app.ChoosePopup("Take Photo")
	waitUntil(t, app, "photo upload", func() bool { return a.uploads.Len() == 1 })

	if got := len(app.Photos); got != 1 {
		t.Fatalf("photos asked for = %d, want 1", got)
	}
	up := a.uploads.Items()[0]
	if up.RoomID != "!photo:example.org" || up.Filename != "IMG_0042.jpg" || up.MIME != "image/jpeg" || !up.IsImage || !up.Temporary {
		t.Fatalf("unexpected photo upload: %+v", up)
	}
}

func TestComposerTakePhotoCancelAndFailure(t *testing.T) {
	a, app := newTakePhotoTestApp(t, core.Environment{OS: core.OSIOS, Camera: true})

	// Cancelling the camera uploads nothing.
	app.Press("id:composer-add")
	app.Advance(0)
	app.ChoosePopup("Take Photo")
	app.Settle()
	if got := len(app.Photos); got != 1 {
		t.Fatalf("photos asked for = %d, want 1", got)
	}
	if a.uploads.Len() != 0 {
		t.Fatalf("a cancelled photo enqueued %d uploads", a.uploads.Len())
	}

	// A camera that fails says so and uploads nothing.
	app.TakePhoto = func(nsgotest.ImagePick) (*core.PickedFile, error) {
		return nil, errors.New("permission refused")
	}
	app.Press("id:composer-add")
	app.Advance(0)
	app.ChoosePopup("Take Photo")
	waitUntil(t, app, "camera failure toast", func() bool { return app.Exists("text:Could not use the camera") })
	if a.uploads.Len() != 0 {
		t.Fatalf("a failed photo enqueued %d uploads", a.uploads.Len())
	}
}

func TestComposerTakePhotoOnlyOnMobileWithCamera(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  core.Environment
	}{
		{"desktop with a camera", core.Environment{OS: core.OSLinux, Camera: true}},
		{"phone without a camera", core.Environment{OS: core.OSAndroid}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, app := newTakePhotoTestApp(t, tc.env)
			app.Press("id:composer-add")
			app.Advance(0)
			if tc.env.OS == core.OSAndroid {
				items := app.PopupMenu
				menuItemAt(t, items, "Upload")
				if slices.Contains(menuLabels(items), "Take Photo") {
					t.Fatal("native add menu offers Take Photo")
				}
				return
			}
			app.Find("label:Upload")
			if app.Exists("label:Take Photo") {
				t.Fatal("the add menu offers Take Photo")
			}
		})
	}
}
