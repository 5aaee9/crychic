// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/png"
	"math"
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
	a.lightbox.openFrom(a.chatRootScope(), target, lightboxOrigin{ref: thumb, radius: uiPt(10), fit: core.Cover})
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

func TestLightboxReversesFromContainedPicture(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)
	thumb := &a.chatView.boxRef
	target := &lightboxTarget{Data: zoomTestPNG(t, 100, 10), DataKey: "wide", Caption: "Panorama"}
	a.lightbox.openFrom(a.chatRootScope(), target, lightboxOrigin{ref: thumb, inset: 1, fit: core.Contain})
	stepUntil(t, app, "panorama to start opening", func() bool { return app.Exists("id:lightbox-zoom") })
	box, _ := thumb.Bounds()
	from := containBounds(100, 10, insetBounds(box, 1))
	frame := func() core.Bounds { return app.Find("id:lightbox-zoom").WindowFrame() }
	if got := frame(); !nearBounds(got, from, 1) {
		t.Fatalf("panorama starts at %+v, want %+v", got, from)
	}
	app.Advance(80 * time.Millisecond)
	mid := frame()
	opacity := func() float32 { return app.Animated("id:zoom-panel").Opacity }
	before := opacity()
	if before <= 0 || before >= 1 {
		t.Fatalf("expected partial entrance, opacity %v", before)
	}
	app.Key("escape")
	app.Advance(0)
	if got := frame(); !nearBounds(got, mid, 1) || opacity() != before {
		t.Fatalf("close jumped from %+v at %v to %+v at %v", mid, before, got, opacity())
	}
	app.Advance(80 * time.Millisecond)
	if opacity() >= before || opacity() <= 0 || !app.Exists("text:Panorama") || !app.Exists("id:lightbox-picture") {
		t.Fatalf("lost picture, title or reverse motion during exit: opacity %v -> %v", before, opacity())
	}
	stepUntil(t, app, "reverse to finish", func() bool { return a.lightbox.origin.Get() == nil })
}

func TestLightboxOriginalArrivingInFlight(t *testing.T) {
	preview := image.NewRGBA(image.Rect(0, 0, 40, 20))
	original := image.NewRGBA(image.Rect(0, 0, 400, 200))
	var pixels *core.Signal[*image.RGBA]
	var progress *core.AnimatedValue
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pixels = core.NewSignal(cx, preview)
		progress = core.NewAnimatedValue(cx, 0)
		f := &lightboxFlight{
			src:   core.ImageSource{Pixels: preview, Version: 1},
			thumb: core.Bounds{Size: core.Size{Width: 40, Height: 20}},
			image: core.Bounds{Size: core.Size{Width: 400, Height: 200}},
		}
		z := &lightboxZoom{
			popupZoom: popupZoom{progress: progress, closing: core.NewSignal(cx, false)},
			flight:    core.NewSignal(cx, f),
			pixels:    func() (*image.RGBA, uint64) { return pixels.Get(), 1 },
		}
		return core.Group{
			core.View{TestID: "stage", StyleFunc: func() core.Style {
				opacity, fade := z.stageOpacity()
				return core.Style{Width: core.Pt(400), Height: core.Pt(200), Opacity: opacity, Animated: &core.AnimatedStyle{Opacity: fade}}
			}}, z.Layer(),
		}
	}, nsgotest.Size(600, 400), nsgotest.ManualFrames())
	app.Advance(16 * time.Millisecond)
	app.Post(func() { progress.Set(0.6) })
	app.Advance(0)
	before := app.Find("id:lightbox-zoom").WindowFrame()
	app.Post(func() { pixels.Set(original) })
	app.Advance(0)
	if got := app.Find("id:lightbox-zoom").WindowFrame(); got != before {
		t.Fatalf("original changed the flight: %+v -> %+v", before, got)
	}
	for _, tc := range []struct {
		at             float64
		stage, preview float32
	}{
		{0.6, 0, 1}, {0.97, 0.5, 1}, {0.99, 1, 0.5}, {1, 1, 0},
	} {
		app.Post(func() { progress.Set(tc.at) })
		app.Advance(0)
		stage, flight := app.Animated("id:stage").Opacity, app.Animated("id:lightbox-zoom").Opacity
		if math.Abs(float64(stage-tc.stage)) > 0.001 || math.Abs(float64(flight-tc.preview)) > 0.001 {
			t.Fatalf("at %.2f: stage/preview opacity %.3f/%.3f, want %.3f/%.3f", tc.at, stage, flight, tc.stage, tc.preview)
		}
	}
}

func TestLightboxOpensWithoutZoomUnderReducedMotion(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760),
		nsgotest.Environment(core.Environment{Locale: "en-US", ReduceMotion: true}))
	app.Advance(0)

	target := &lightboxTarget{Data: zoomTestPNG(t, 40, 20), DataKey: "zoom-test", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), target, lightboxOrigin{ref: &a.chatView.boxRef, radius: uiPt(10), fit: core.Cover})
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
	a.lightbox.openFrom(a.chatRootScope(), first, lightboxOrigin{ref: thumb, radius: uiPt(10), fit: core.Cover})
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
	a.lightbox.openFrom(a.chatRootScope(), second, lightboxOrigin{ref: thumb, radius: uiPt(10), fit: core.Cover})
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
	a.lightbox.openFrom(a.chatRootScope(), first, lightboxOrigin{ref: thumb, radius: uiPt(10), fit: core.Cover})
	stepUntil(t, app, "first picture to fly out", func() bool { return app.Exists("id:lightbox-zoom") })
	stepUntil(t, app, "first picture to land", func() bool { return !app.Exists("id:lightbox-zoom") })

	// Begin closing so the shrink-out flight is active, then immediately open
	// another picture before OnClosed runs.
	app.Key("escape")
	stepUntil(t, app, "first picture shrink-out to start", func() bool { return a.lightbox.Get() == nil && app.Exists("id:lightbox-zoom") })

	second := &lightboxTarget{Data: zoomTestPNG(t, 20, 40), DataKey: "zoom-reopen-2", ReadOnly: true}
	a.lightbox.openFrom(a.chatRootScope(), second, lightboxOrigin{ref: thumb, radius: uiPt(10), fit: core.Cover})
	stepUntil(t, app, "new flight to start", func() bool { return app.Exists("id:lightbox-zoom") && app.Animated("id:zoom-panel").Opacity == 0 })
	stepUntil(t, app, "second picture to land on stage", func() bool { return !app.Exists("id:lightbox-zoom") })
	if a.lightbox.Get() != second {
		t.Fatal("the viewer did not open the second picture during shrink-out")
	}
}
