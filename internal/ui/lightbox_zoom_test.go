// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func zoomTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// stepUntil moves the clock a frame at a time until cond holds.
func stepUntil(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(uiWaitLimit)
	for time.Now().Before(deadline) {
		app.Advance(16 * time.Millisecond)
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestLightboxZoomsOutOfAndBackIntoThumbnail(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)

	thumb := &a.chatView.boxRef
	if _, ok := thumb.Bounds(); !ok {
		t.Fatal("timeline box is not mounted to open from")
	}
	target := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-test", ReadOnly: true}
	a.openLightboxFrom(a.chatRootScope(), target, thumb, 0, uiPt(10))
	if a.lightboxOrigin.Get() == nil {
		t.Fatal("opening from a mounted thumbnail did not keep it as the origin")
	}

	stepUntil(t, app, "the picture to fly out of the thumbnail", func() bool { return app.Exists("id:lightbox-zoom") })
	// It starts on the thumbnail and grows into the 2:1 picture on the stage.
	from, _ := thumb.Bounds()
	if f := app.Find("id:lightbox-zoom").WindowFrame(); !nearBounds(f, from, 1) {
		t.Fatalf("stand-in starts at %+v, want the thumbnail's %+v", f, from)
	}
	var last core.Bounds
	for range 14 {
		app.Advance(16 * time.Millisecond)
		if app.Exists("id:lightbox-zoom") {
			last = app.Find("id:lightbox-zoom").WindowFrame()
		}
	}
	if last.Size.Height <= 0 || last.Size.Width/last.Size.Height < 1.98 || last.Size.Width/last.Size.Height > 2.02 {
		t.Fatalf("stand-in ends at %+v, want the picture's 2:1 frame on the stage", last)
	}
	stepUntil(t, app, "the picture to land on the stage", func() bool { return !app.Exists("id:lightbox-zoom") })
	if a.lightbox.Get() != target {
		t.Fatal("the viewer closed while the picture flew in")
	}

	app.Key("escape")
	stepUntil(t, app, "the viewer to close", func() bool { return a.lightbox.Get() == nil })
	if !app.Exists("id:lightbox-zoom") {
		t.Fatal("closing did not fly the picture back into its thumbnail")
	}
	stepUntil(t, app, "the viewer to finish closing", func() bool { return a.lightboxOrigin.Get() == nil })
}

func TestLightboxOpensWithoutZoomUnderReducedMotion(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760),
		nsgotest.Environment(core.Environment{Locale: "en-US", ReduceMotion: true}))
	app.Advance(0)

	target := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-test", ReadOnly: true}
	a.openLightboxFrom(a.chatRootScope(), target, &a.chatView.boxRef, 0, uiPt(10))
	if a.lightboxOrigin.Get() != nil {
		t.Fatal("reduced motion still zoomed the picture out of its thumbnail")
	}
	if a.lightbox.Get() != target {
		t.Fatal("the viewer did not open")
	}
}

func TestContainBoundsCentersPicture(t *testing.T) {
	box := core.Bounds{Origin: core.Point{X: 10, Y: 20}, Size: core.Size{Width: 200, Height: 100}}
	got := containBounds(40, 40, box)
	want := core.Bounds{Origin: core.Point{X: 60, Y: 20}, Size: core.Size{Width: 100, Height: 100}}
	if got != want {
		t.Fatalf("containBounds = %+v, want %+v", got, want)
	}
}

func nearBounds(a, b core.Bounds, d core.Points) bool {
	near := func(x, y core.Points) bool { return x-y <= d && y-x <= d }
	return near(a.Origin.X, b.Origin.X) && near(a.Origin.Y, b.Origin.Y) &&
		near(a.Size.Width, b.Size.Width) && near(a.Size.Height, b.Size.Height)
}
