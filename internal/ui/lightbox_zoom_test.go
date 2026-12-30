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
	a.lightbox.openFrom(a.chatRootScope(), target, thumb, 0, uiPt(10))
	if a.lightbox.origin.Get() == nil {
		t.Fatal("opening from a mounted thumbnail did not keep it as the origin")
	}

	stepUntil(t, app, "the picture to fly out of the thumbnail", func() bool { return app.Exists("id:lightbox-zoom") })
	// It starts on the thumbnail and grows into the 2:1 picture on the stage.
	from, _ := thumb.Bounds()
	if f := app.Find("id:lightbox-zoom").WindowFrame(); !nearBounds(f, from, 1) {
		t.Fatalf("stand-in starts at %+v, want the thumbnail's %+v", f, from)
	}
	to := app.Find("id:lightbox-picture").WindowFrame()
	checkFrame := func() float32 {
		t.Helper()
		progress := app.Animated("id:zoom-panel").Opacity
		if backdrop := app.Animated("id:zoom-backdrop").Opacity; backdrop != progress {
			t.Fatalf("backdrop opacity %v, dialog opacity %v", backdrop, progress)
		}
		mix := func(a, b core.Points) core.Points { return a + (b-a)*core.Points(progress) }
		want := core.Bounds{
			Origin: core.Point{X: mix(from.Origin.X, to.Origin.X), Y: mix(from.Origin.Y, to.Origin.Y)},
			Size:   core.Size{Width: mix(from.Size.Width, to.Size.Width), Height: mix(from.Size.Height, to.Size.Height)},
		}
		if got := app.Find("id:lightbox-zoom").WindowFrame(); !nearBounds(got, want, 1) {
			t.Fatalf("at opacity %.3f picture = %+v, want %+v", progress, got, want)
		}
		return progress
	}
	if !nearBounds(to, containBounds(40, 20, to), 1) || to.Size.Width == 0 {
		t.Fatalf("bad stage picture: %+v", to)
	}
	if progress := checkFrame(); progress != 0 {
		t.Fatalf("dialog started before picture: %v", progress)
	}
	for range 16 {
		app.Advance(16 * time.Millisecond)
		checkFrame()
	}
	stepUntil(t, app, "the picture to land on the stage", func() bool { return !app.Exists("id:lightbox-zoom") })
	if got := app.Find("id:lightbox-picture").WindowFrame(); !nearBounds(got, to, 1) {
		t.Fatalf("landed at %+v, want %+v", got, to)
	}
	if a.lightbox.Get() != target {
		t.Fatal("the viewer closed while the picture flew in")
	}

	app.Key("escape")
	stepUntil(t, app, "the viewer to close", func() bool { return a.lightbox.Get() == nil })
	if !app.Exists("id:lightbox-zoom") {
		t.Fatal("closing did not fly the picture back into its thumbnail")
	}
	for range 12 {
		app.Advance(16 * time.Millisecond)
		checkFrame()
	}
	stepUntil(t, app, "the viewer to finish closing", func() bool { return a.lightbox.origin.Get() == nil })
}

func TestLightboxOpensWithoutZoomUnderReducedMotion(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760),
		nsgotest.Environment(core.Environment{Locale: "en-US", ReduceMotion: true}))
	app.Advance(0)

	target := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-test", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), target, &a.chatView.boxRef, 0, uiPt(10))
	if a.lightbox.origin.Get() != nil {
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

func TestLightboxPredictiveBackResetsZoomForNextPicture(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 844), nsgotest.Environment(mobileTestEnv()), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)

	a.selectRoom("!room:example.org")
	stepUntil(t, app, "chat timeline box to mount", func() bool {
		_, ok := a.chatView.boxRef.Bounds()
		return ok
	})

	thumb := &a.chatView.boxRef
	first := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-pb-1", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), first, thumb, 0, uiPt(10))
	stepUntil(t, app, "first picture to fly out of thumbnail", func() bool { return app.Exists("id:lightbox-zoom") })
	stepUntil(t, app, "first picture to land on stage", func() bool { return !app.Exists("id:lightbox-zoom") })

	// Dismiss the lightbox with Android's predictive back gesture, which unmounts
	// the dialog immediately without running base.Dialog's exit transition.
	g := app.StartBack(core.BackEdgeLeft, 0.5)
	g.Finish()
	app.Advance(16 * time.Millisecond)
	if a.lightbox.Get() != nil {
		t.Fatal("predictive back did not close the lightbox")
	}
	if a.lightbox.origin.Get() != nil {
		t.Fatal("predictive back left lightboxOrigin set after instant unmount")
	}
	if app.Exists("id:lightbox-zoom") {
		t.Fatal("predictive back left a stale lightbox-zoom flight mounted")
	}

	// Opening a second picture must grow and land normally instead of replaying
	// the previous picture's stale shrink-out flight.
	second := &lightboxTarget{Data: zoomTestPNG(t, 20, 40), DataKey: "zoom-pb-2", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), second, thumb, 0, uiPt(10))
	stepUntil(t, app, "second picture to fly out of thumbnail", func() bool { return app.Exists("id:lightbox-zoom") })
	var last core.Bounds
	for range 14 {
		app.Advance(16 * time.Millisecond)
		if app.Exists("id:lightbox-zoom") {
			last = app.Find("id:lightbox-zoom").WindowFrame()
		}
	}
	if last.Size.Height <= 0 || last.Size.Width/last.Size.Height < 0.48 || last.Size.Width/last.Size.Height > 0.52 {
		t.Fatalf("second stand-in ends at %+v, want the second picture's 1:2 frame on the stage", last)
	}
	stepUntil(t, app, "second picture to land on stage", func() bool { return !app.Exists("id:lightbox-zoom") })
	if a.lightbox.Get() != second {
		t.Fatal("the viewer did not keep the second picture open")
	}
}

func TestLightboxReopenDuringShrinkOutClearsPreviousFlight(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)

	thumb := &a.chatView.boxRef
	first := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-reopen-1", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), first, thumb, 0, uiPt(10))
	stepUntil(t, app, "first picture to fly out", func() bool { return app.Exists("id:lightbox-zoom") })
	stepUntil(t, app, "first picture to land", func() bool { return !app.Exists("id:lightbox-zoom") })

	// Begin closing so the shrink-out flight is active, then immediately open
	// another picture before OnClosed runs.
	app.Key("escape")
	stepUntil(t, app, "first picture shrink-out to start", func() bool { return a.lightbox.Get() == nil && app.Exists("id:lightbox-zoom") })

	second := &lightboxTarget{Data: zoomTestPNG(t, 20, 40), DataKey: "zoom-reopen-2", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), second, thumb, 0, uiPt(10))
	stepUntil(t, app, "second picture to land on stage", func() bool { return !app.Exists("id:lightbox-zoom") })
	if a.lightbox.Get() != second {
		t.Fatal("the viewer did not open the second picture during shrink-out")
	}
}
