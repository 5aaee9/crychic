// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newLightboxFullscreenApp(t *testing.T, env core.Environment, opts ...nsgotest.Option) (*App, *nsgotest.App, *state.Message) {
	t.Helper()
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	imgMsg := &state.Message{
		EventID:    "$img1",
		RoomID:     rid,
		MsgType:    "m.image",
		MediaMXC:   "mxc://ex/1",
		Body:       "Sunset photo",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.Timelines[rid] = []*state.Message{imgMsg}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetInitialRoom(rid)

	opts = append(opts, nsgotest.Size(1200, 800), nsgotest.Environment(env))
	app := nsgotest.Start(t, a.Root, opts...)
	return a, app, imgMsg
}

func fullScreenRequests(reqs []nsgotest.WindowRequest) []bool {
	var out []bool
	for _, r := range reqs {
		if r.Action == nsgotest.WindowSetFullScreen {
			out = append(out, r.On)
		}
	}
	return out
}

func TestLightboxFullscreenResizeMotion(t *testing.T) {
	a, app, msg := newLightboxFullscreenApp(t, core.Environment{OS: core.OSLinux, CanFullScreen: true}, nsgotest.ManualFrames())
	a.lightbox.Set(lightboxTargetFromMessage(msg))
	app.Advance(time.Second)
	dialog := func() *nsgotest.View { return app.Find("role:dialog Image Preview") }
	start := dialog().Frame.Size.Width
	app.Key("f")
	app.Advance(60 * time.Millisecond)
	mid := dialog().ShownFrame.Size.Width
	if mid <= start || mid >= 1200 {
		t.Fatalf("entry jumped from %v to %v", start, mid)
	}
	app.Resize(1600, 1000)
	if got := dialog().ShownFrame.Size.Width; got != mid {
		t.Fatalf("resize interrupted motion: %v -> %v", mid, got)
	}
	app.Advance(time.Second)
	app.Key("escape")
	app.Advance(60 * time.Millisecond)
	if got := dialog().ShownFrame.Size.Width; got >= 1600 || got <= dialog().Frame.Size.Width {
		t.Fatalf("exit skipped intermediate width: %v", got)
	}
	app.Advance(time.Second)
	app.Resize(900, 700)
	if d := dialog(); d.ShownFrame != d.Frame {
		t.Fatalf("manual resize lagged: %v vs %v", d.ShownFrame, d.Frame)
	}
}

func TestLightboxPhonePreviewFillsWindowWithoutEnteringFullscreen(t *testing.T) {
	for _, kind := range []string{"m.image", "m.video"} {
		t.Run(kind, func(t *testing.T) {
			env := core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone, Locale: "en-US"}
			a, app, msg := newLightboxFullscreenApp(t, env)
			app.Resize(390, 844)
			preview := *msg
			preview.MsgType = kind
			a.lightbox.Set(lightboxTargetFromMessage(&preview))
			settleMobileFullScreenDialog(t, app)

			frame := app.Find("role:dialog >> role:dialog").WindowFrame()
			if frame != (core.Bounds{Size: core.Size{Width: 390, Height: 844}}) {
				t.Fatalf("preview frame = %+v, want full phone window", frame)
			}
			if !app.Exists(`role:dialog >> label:"Back"`) || app.Exists(`role:dialog >> label:"Close"`) || app.Exists("id:lightbox-fullscreen-controls") {
				t.Fatal("mobile preview should show a Back button on the left without a Close button or immersive fullscreen controls")
			}
			for _, selector := range []string{`label:"Zoom in"`, `label:"Zoom out"`, `label:"Reset zoom"`, `text:"100%"`} {
				if app.Exists("role:dialog >> " + selector) {
					t.Errorf("phone preview shows a zoom control: %s", selector)
				}
			}

			app.Back()
			app.Advance(0)
			if a.lightbox.Get() != nil || a.selectedRoom.Get() != msg.RoomID {
				t.Fatal("one back press should close the preview and return to the same room")
			}
		})
	}
}

func openLightboxGallery(t *testing.T, env core.Environment) (*App, *nsgotest.App) {
	t.Helper()
	a, app, _ := newLightboxFullscreenApp(t, env)
	if env.Idiom == core.IdiomPhone {
		app.Resize(390, 844)
	}
	gallery := make([]*lightboxTarget, 3)
	for i := range gallery {
		gallery[i] = &lightboxTarget{Data: zoomTestPNG(t, 80+i, 60), DataKey: fmt.Sprint(i), Gallery: gallery, GalleryIndex: i, ReadOnly: true}
	}
	a.lightbox.Set(gallery[1])
	stepUntil(t, app, "gallery picture", func() bool { return app.Exists("id:lightbox-picture") })
	app.Advance(motionNav)
	return a, app
}

func TestLightboxEdgeNavigation(t *testing.T) {
	a, app := openLightboxGallery(t, core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop})
	const stage = "id:lightbox-stage"
	size := app.Find(stage).Frame.Size
	check := func(prev, next bool) {
		t.Helper()
		app.Advance(motionMicro)
		left, right := app.Find("label:Previous").Style.Opacity, app.Find("label:Next").Style.Opacity
		if (left == 1) != prev || (right == 1) != next {
			t.Fatalf("arrow opacities = %v, %v; want visible = %v, %v", left, right, prev, next)
		}
	}
	check(true, true)
	app.Advance(lightboxHintDuration)
	check(false, false)
	app.Hover(stage)
	check(false, false)
	app.HoverAt(stage, core.Point{X: 4, Y: size.Height / 2})
	check(true, false)
	app.Hover(stage)
	check(true, false)
	app.HoverAt(stage, core.Point{X: size.Width - 4, Y: size.Height / 2})
	app.Advance(lightboxLeaveDelay)
	check(false, true)
	app.HoverOut()
	app.Advance(lightboxLeaveDelay)
	check(false, false)
	app.Key("right")
	if a.lightbox.Get().GalleryIndex != 2 || app.Exists("label:Next") {
		t.Fatal("Right did not reach the last image")
	}
	app.Key("left")
	if a.lightbox.Get().GalleryIndex != 1 {
		t.Fatal("Left did not return to the middle image")
	}
	app.Key("f")
	app.Advance(lightboxHintDuration + motionNormal)
	if app.FindMounted("id:lightbox-fullscreen-controls").Style.Opacity != 0 || len(app.QueryMounted("id:lightbox-fullscreen-bar")) != 0 {
		t.Fatal("fullscreen controls stayed visible")
	}
	app.HoverAt(stage, core.Point{X: 200, Y: 5})
	app.Advance(motionNormal)
	if app.Find("id:lightbox-fullscreen-controls").Style.Opacity != 1 {
		t.Fatal("top edge did not reveal fullscreen controls")
	}
	check(false, false)
}

func TestLightboxTouchNavigation(t *testing.T) {
	a, app := openLightboxGallery(t, core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone})
	const stage = "id:lightbox-stage"
	h := app.Find(stage).Frame.Size.Height / 2
	app.Advance(lightboxHintDuration + motionMicro)
	app.Touch(stage, core.Point{X: 30, Y: h}).Lift()
	app.Advance(motionMicro)
	if a.lightbox.Get().GalleryIndex != 1 || app.Find("label:Previous").Style.Opacity != 1 {
		t.Fatal("tap on hidden previous button should reveal controls without navigating")
	}
	app.Touch(stage, core.Point{X: 195, Y: h}).Lift()
	app.Advance(motionMicro)
	if app.Find("label:Previous").Style.Opacity != 0 {
		t.Fatal("second tap should hide controls")
	}
	swipe := func(dx, dy core.Points, want int) {
		t.Helper()
		f := app.Touch(stage, core.Point{X: 195, Y: h})
		f.Move(core.Point{X: 195 + dx/2, Y: h + dy/2})
		f.Move(core.Point{X: 195 + dx, Y: h + dy})
		f.Lift()
		if got := a.lightbox.Get().GalleryIndex; got != want {
			t.Fatalf("swipe (%v,%v): index = %d, want %d", dx, dy, got, want)
		}
	}
	swipe(-20, 0, 1)
	swipe(-80, 100, 1)
	swipe(-100, 0, 2)
	swipe(100, 0, 1)
	app.DoublePress("id:lightbox-picture")
	swipe(100, 0, 1)
}

func TestLightboxFullscreenToolbarMaterial(t *testing.T) {
	env := core.Environment{OS: core.OSMacOS, OSVersion: core.OSVersion{Major: 26}, Idiom: core.IdiomDesktop, Locale: "en-US", ReduceMotion: true}
	a, app := openLightboxGallery(t, env)
	app.Key("f")
	app.HoverAt("id:lightbox-stage", core.Point{X: 200, Y: 5})
	const bar = "id:lightbox-fullscreen-bar"
	controls := []string{"id:lightbox-exit-fullscreen", "label:Close"}
	checkMediaToolbar(t, app, env, bar, controls...)
	checkFlat := func() {
		t.Helper()
		for _, sel := range controls {
			st := app.Find(bar + " >> " + sel).Style
			if st.Background != core.Transparent || st.BorderWidth != 0 || st.Glass != core.GlassNone || st.Effects != nil {
				t.Errorf("%s has its own surface", sel)
			}
		}
	}
	checkFlat()
	app.HoverAt("id:lightbox-stage", core.Point{X: 5, Y: 200})
	if len(app.QueryMounted(bar)) != 0 {
		t.Fatal("reduced motion should remove hidden glass immediately")
	}
	app.HoverAt("id:lightbox-stage", core.Point{X: 200, Y: 5})
	if app.Find(bar).Style.Glass != core.GlassRegular {
		t.Fatal("top edge did not restore glass")
	}
	for _, fallback := range []core.Environment{
		{OS: core.OSLinux},
		{OS: env.OS, OSVersion: env.OSVersion, ReduceTransparency: true},
		{OS: env.OS, OSVersion: env.OSVersion, IncreaseContrast: true},
	} {
		fallback.Idiom, fallback.Locale = env.Idiom, env.Locale
		app.SetEnvironment(fallback)
		app.Settle()
		if st := app.Find(bar).Style; st.Glass != core.GlassNone || st.Background != a.roles().Popover || st.BorderColor != a.roles().Border {
			t.Fatalf("%s: expected a neutral popover (reduce transparency=%v, increase contrast=%v)", fallback.OS, fallback.ReduceTransparency, fallback.IncreaseContrast)
		}
		checkFlat()
	}
}

func TestLightboxFullscreenTouchTargets(t *testing.T) {
	for _, tc := range []struct {
		os      core.OS
		minSize core.Points
	}{{core.OSIOS, 44}, {core.OSAndroid, 48}} {
		t.Run(string(tc.os), func(t *testing.T) {
			_, app := openLightboxGallery(t, core.Environment{OS: tc.os, Idiom: core.IdiomPhone, ReduceMotion: true})
			app.Resize(320, 640)
			app.Key("f")
			app.Settle()
			const bar = "id:lightbox-fullscreen-bar >> "
			exit := app.Find(bar + "id:lightbox-exit-fullscreen").WindowFrame()
			closeButton := app.Find(bar + "label:Close").WindowFrame()
			if min(exit.Size.Width, exit.Size.Height, closeButton.Size.Width, closeButton.Size.Height) < tc.minSize ||
				exit.Origin.X+exit.Size.Width > closeButton.Origin.X || closeButton.Origin.X+closeButton.Size.Width > 320 {
				t.Fatalf("fullscreen buttons: exit %v, close %v, minimum %v", exit, closeButton, tc.minSize)
			}
		})
	}
}

func TestLightboxFullscreenToolbarFade(t *testing.T) {
	env := core.Environment{OS: core.OSIOS, OSVersion: core.OSVersion{Major: 26}, Idiom: core.IdiomPhone, Locale: "en-US"}
	a, app := openLightboxGallery(t, env)
	app.Key("f")
	app.Advance(motionNav)
	const stage, bar = "id:lightbox-stage", "id:lightbox-fullscreen-bar"
	id := app.Find(bar).ID
	frame := app.Find(stage).WindowFrame()
	center := core.Point{X: frame.Size.Width / 2, Y: frame.Size.Height / 2}
	closeFrame := app.Find(bar + " >> label:Close").WindowFrame()
	closePoint := core.Point{
		X: closeFrame.Origin.X + closeFrame.Size.Width/2 - frame.Origin.X,
		Y: closeFrame.Origin.Y + closeFrame.Size.Height/2 - frame.Origin.Y,
	}
	app.Touch(stage, center).Lift()
	app.Advance(motionQuick / 2)
	if v := app.FindMounted(bar); v.ID != id || v.Style.Glass != core.GlassRegular {
		t.Fatal("toolbar lost its glass during fade-out")
	}
	app.Touch(stage, closePoint).Lift()
	app.Advance(motionNormal)
	if a.lightbox.Get() == nil || app.Find(bar).ID != id || len(app.QueryMounted(bar)) != 1 {
		t.Fatal("tap during fade-out should reveal the same toolbar without closing the lightbox")
	}
	app.Touch(stage, center).Lift()
	app.Advance(motionNormal)
	if len(app.QueryMounted(bar)) != 0 {
		t.Fatal("hidden fullscreen toolbar stayed mounted")
	}
}

func TestLightboxFullscreenButtonAndLayout(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	dlg := app.Find("role:dialog Image Preview")
	if dlg.Frame.Size.Width >= 1200 || dlg.Frame.Size.Height >= 800 {
		t.Fatalf("normal lightbox should be bounded below window size, got %+v", dlg.Frame)
	}
	if !app.Exists("label:Fullscreen") || !app.Exists("id:lightbox-sender-pill") {
		t.Fatalf("expected Fullscreen button and bottom message bar in normal mode")
	}
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("floating fullscreen controls should be hidden in normal mode")
	}
	for _, selector := range []string{`label:"Zoom in"`, `label:"Zoom out"`, `text:"100%"`} {
		app.Find("role:dialog >> " + selector)
	}

	app.Press("label:Fullscreen")
	app.Advance(0)

	if got := fullScreenRequests(app.Window); len(got) != 1 || !got[0] {
		t.Fatalf("WindowSetFullScreen requests = %v, want [true]", got)
	}
	dlg = app.Find("role:dialog Image Preview")
	if dlg.Frame.Origin.X != 0 || dlg.Frame.Origin.Y != 0 || dlg.Frame.Size.Width != 1200 || dlg.Frame.Size.Height != 800 {
		t.Fatalf("fullscreen lightbox frame = %+v, want 0,0 1200x800", dlg.Frame)
	}
	if app.Exists("label:Fullscreen") || app.Exists("label:Zoom in") || app.Exists("id:lightbox-sender-pill") {
		t.Fatalf("header controls and bottom message bar should be hidden in fullscreen")
	}
	if !app.Exists("id:lightbox-fullscreen-controls") || !app.Exists("id:lightbox-exit-fullscreen") {
		t.Fatalf("expected floating fullscreen controls in fullscreen mode")
	}

	app.Press("id:lightbox-exit-fullscreen")
	app.Advance(0)

	if got := fullScreenRequests(app.Window); len(got) != 2 || got[1] {
		t.Fatalf("WindowSetFullScreen requests after exit = %v, want [true false]", got)
	}
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("floating fullscreen controls should hide after exiting fullscreen")
	}
	if !app.Exists("label:Fullscreen") || !app.Exists("id:lightbox-sender-pill") {
		t.Fatalf("header and bottom message bar should return after exiting fullscreen")
	}
	dlg = app.Find("role:dialog Image Preview")
	if dlg.Frame.Size.Width >= 1200 || dlg.Frame.Size.Height >= 800 {
		t.Fatalf("restored lightbox should be bounded again, got %+v", dlg.Frame)
	}
}

func TestLightboxFullscreenShortcutsAndEscapeOrder(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Key("f")
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("expected f to enter fullscreen")
	}

	// First Escape exits fullscreen without closing the lightbox.
	app.Key("escape")
	app.Advance(0)
	if a.lightbox.Get() == nil {
		t.Fatalf("first Escape in fullscreen should not close lightbox")
	}
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("first Escape should exit fullscreen")
	}

	// F11 toggles fullscreen on and off.
	app.Key("f11")
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("expected F11 to enter fullscreen")
	}
	app.Key("f11")
	app.Advance(0)
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("expected second F11 to exit fullscreen")
	}

	// Escape outside fullscreen closes the lightbox.
	app.Key("escape")
	app.Advance(0)
	if a.lightbox.Get() != nil {
		t.Fatalf("Escape outside fullscreen should close lightbox")
	}

	want := []bool{true, false, true, false}
	if got := fullScreenRequests(app.Window); len(got) != len(want) {
		t.Fatalf("WindowSetFullScreen requests = %v, want %v", got, want)
	} else {
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("WindowSetFullScreen requests = %v, want %v", got, want)
			}
		}
	}
}

func TestLightboxFullscreenPreservesPreexistingOSFullScreen(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true, FullScreen: true}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Fullscreen")
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("expected fullscreen layout even when window was already OS fullscreen")
	}
	app.Press("id:lightbox-exit-fullscreen")
	app.Advance(0)
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("expected exit fullscreen to restore normal lightbox")
	}
	if got := fullScreenRequests(app.Window); len(got) != 0 {
		t.Fatalf("should not alter preexisting OS fullscreen state, got %v", got)
	}
}

func TestLightboxFullscreenSyncsExternalOSExit(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Fullscreen")
	app.Advance(0)

	// Simulate OS entering fullscreen, then user exiting via window manager.
	env.FullScreen = true
	app.SetEnvironment(env)
	app.Advance(0)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("lightbox should stay fullscreen once OS enters fullscreen")
	}

	env.FullScreen = false
	app.SetEnvironment(env)
	app.Advance(0)
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("lightbox should exit fullscreen when OS leaves fullscreen externally")
	}
	if !app.Exists("label:Fullscreen") {
		t.Fatalf("header should be restored after external OS fullscreen exit")
	}
	if got := fullScreenRequests(app.Window); len(got) != 1 || !got[0] {
		t.Fatalf("external OS exit should not emit redundant SetFullScreen(false), got %v", got)
	}
}

func TestLightboxFullscreenCloseRestoresOSFullScreen(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Fullscreen")
	app.Advance(0)
	app.Press("id:lightbox-fullscreen-controls >> label:Close")
	app.Advance(0)

	if a.lightbox.Get() != nil {
		t.Fatalf("expected floating Close to close lightbox")
	}
	if got := fullScreenRequests(app.Window); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("closing fullscreen lightbox should restore OS fullscreen, got %v", got)
	}
}

func TestLightboxFullscreenFallbackWithoutOSFullScreen(t *testing.T) {
	env := core.Environment{OS: core.OSWeb, CanFullScreen: false}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Fullscreen")
	app.Advance(0)

	dlg := app.Find("role:dialog Image Preview")
	if dlg.Frame.Size.Width != 1200 || dlg.Frame.Size.Height != 800 {
		t.Fatalf("fallback fullscreen should still fill window, got %+v", dlg.Frame)
	}
	if got := fullScreenRequests(app.Window); len(got) != 0 {
		t.Fatalf("should not emit WindowSetFullScreen when CanFullScreen is false, got %v", got)
	}
	app.Key("escape")
	app.Advance(0)
	if a.lightbox.Get() == nil || app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("Escape should exit fallback fullscreen while keeping lightbox open")
	}
}

func TestLightboxFullscreenDisabledWhileEditing(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop, CanFullScreen: true}
	a, app, _ := newLightboxFullscreenApp(t, env)

	imgPath := filepath.Join(t.TempDir(), "sample.png")
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 100, G: 150, B: 200, A: 255})
		}
	}
	f, err := os.Create(imgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	a.lightbox.Set(&lightboxTarget{LocalPath: imgPath, Filename: "sample.png"})
	waitUntil(t, app, "edit button visible", func() bool { return app.Exists("label:Edit image") })

	app.Press("label:Edit image")
	app.Advance(0)

	if app.Exists("label:Fullscreen") {
		t.Fatalf("Fullscreen button should be hidden in edit mode")
	}
	app.Key("f")
	app.Key("f11")
	app.Advance(0)
	if !app.Exists("id:image-editor-toolbar") {
		t.Fatalf("edit toolbar should remain visible after f/f11")
	}
	if app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatalf("f/f11 should not enter fullscreen in edit mode")
	}
	if got := fullScreenRequests(app.Window); len(got) != 0 {
		t.Fatalf("edit mode should not emit WindowSetFullScreen, got %v", got)
	}
}

func TestLightboxStageCursorShowsHandWhileImageCanPan(t *testing.T) {
	cases := []struct {
		name    string
		editing bool
		scale   float32
		panning bool
		want    core.Cursor
	}{
		{"fit", false, 1, false, core.CursorAuto},
		{"zoomed", false, 2.5, false, core.CursorGrab},
		{"dragging", false, 2.5, true, core.CursorGrabbing},
		{"editing", true, 2.5, true, core.CursorAuto},
	}
	for _, tc := range cases {
		if got := lightboxStageCursor(tc.editing, tc.scale, tc.panning); got != tc.want {
			t.Errorf("%s: cursor = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Copy File Name in the viewer's menu copies what the message menu does: the
// file name, else the body standing for it, and nothing for a sticker, whose
// body describes it.
func TestLightboxCopyFileName(t *testing.T) {
	env := core.Environment{OS: core.OSLinux, Idiom: core.IdiomDesktop}
	a, app, imgMsg := newLightboxFullscreenApp(t, env)

	for _, tc := range []struct {
		name     string
		filename string
		sticker  bool
		want     string
	}{
		{name: "file name", filename: "sunset.jpg", want: "sunset.jpg"},
		{name: "body", want: "Sunset photo"},
		{name: "sticker", sticker: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := *imgMsg
			msg.MediaFilename = tc.filename
			msg.IsSticker = tc.sticker
			app.Clipboard = ""
			a.lightbox.Set(lightboxTargetFromMessage(&msg))
			app.Advance(time.Second)

			dlg := app.Find("role:dialog Image Preview")
			app.RightClickAt("role:dialog Image Preview", core.Point{X: dlg.Frame.Size.Width / 2, Y: dlg.Frame.Size.Height / 2})
			app.Advance(0)
			if tc.want == "" {
				if app.Exists("label:Copy File Name") {
					t.Fatalf("Copy File Name should be hidden")
				}
			} else {
				app.Press("label:Copy File Name")
				app.Advance(0)
				if app.Clipboard != tc.want {
					t.Fatalf("clipboard = %q, want %q", app.Clipboard, tc.want)
				}
			}
			app.Key("escape")
			a.lightbox.Set(nil)
			app.Advance(time.Second)
		})
	}
}

func lightboxTestGIF(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := range frames {
		img := image.NewPaletted(image.Rect(0, 0, 4, 2), pal)
		img.SetColorIndex(0, 0, uint8(i%2))
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLightboxAccountSwitchWhileLoading(t *testing.T) {
	for _, kind := range []string{"m.image", "m.video"} {
		t.Run(kind, func(t *testing.T) {
			a, app, msg := newLightboxFullscreenApp(t, core.Environment{OS: core.OSLinux})
			alice, err := matrix.NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), a.store, nil, a.NotifyStateChanged)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(alice.Stop)
			a.bindSession(&matrix.AccountSession{ID: "alice", Store: a.store, Service: alice}, false)
			bob := state.NewStore()
			bob.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@bob:example.org"
			})
			second := &matrix.AccountSession{ID: "bob", Store: bob, Service: matrix.NewLocalService(bob)}
			preview := *msg
			preview.MsgType = kind
			preview.MediaMXC = "mxc://example.org/first"
			a.lightbox.Set(lightboxTargetFromMessage(&preview))
			app.Advance(0)

			// Move to the next item, then leave before its load can settle.
			preview.MediaMXC = "mxc://example.org/next"
			preview.EventID = "$next"
			a.lightbox.Set(lightboxTargetFromMessage(&preview))
			a.bindSession(second, false)
			anim := lightboxTestGIF(t, 3)
			a.lightbox.Set(&lightboxTarget{Data: anim, DataKey: "bob", MIME: "image/gif"})
			waitUntil(t, app, "Bob's preview", func() bool {
				return app.Exists("id:lightbox-picture") && bytes.Equal(app.Find("id:lightbox-picture").Image.Source.Data, anim)
			})
		})
	}
}

func TestLightboxSendingPreviousImageKeepsNewPreview(t *testing.T) {
	if _, err := os.Stat("/dev/fd"); err != nil {
		t.Skip("need /dev/fd to delay reading a local image")
	}
	a, app, msg := newLightboxFullscreenApp(t, core.Environment{OS: core.OSLinux})
	path := filepath.Join(t.TempDir(), "first.png")
	data := encodeUITestPNG(t, 8, 8)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a.lightbox.Set(&lightboxTarget{LocalPath: path, Filename: "first.png", RoomID: msg.RoomID})
	waitUntil(t, app, "first picture", func() bool { return app.Exists("label:Edit image") })

	// Keep Send's read pending until the second picture is on screen.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	defer func() { _ = w.Close() }()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fmt.Sprintf("/dev/fd/%d", r.Fd()), path); err != nil {
		t.Fatal(err)
	}
	app.Press("id:lightbox-send-image")
	if !app.Find("id:lightbox-send-image").Props.Busy {
		t.Fatal("Send did not start reading the first picture")
	}
	next := &lightboxTarget{Data: lightboxTestGIF(t, 3), DataKey: "second", MIME: "image/gif", Filename: "second.gif", RoomID: msg.RoomID}
	a.lightbox.Set(next)
	waitUntil(t, app, "second picture", func() bool {
		return app.Exists("id:lightbox-picture") && bytes.Equal(app.Find("id:lightbox-picture").Image.Source.Data, next.Data)
	})
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, app, "send to finish", func() bool {
		return a.lightbox.Get() == nil || !app.Find("id:lightbox-send-image").Props.Busy
	})
	for _, upload := range a.uploads.Items() {
		_ = os.Remove(upload.Path)
	}
	if a.lightbox.Get() == nil || !bytes.Equal(app.Find("id:lightbox-picture").Image.Source.Data, next.Data) {
		t.Fatal("sending the previous image closed or replaced the new preview")
	}
}

func TestLightboxPlaysAnimatedPicture(t *testing.T) {
	a, app, _ := newLightboxFullscreenApp(t, core.Environment{OS: core.OSLinux})
	anim := lightboxTestGIF(t, 3)
	a.lightbox.Set(&lightboxTarget{Data: anim, DataKey: "anim-test", MIME: "image/gif", Filename: "anim.gif"})
	picture := func() core.ImageSource { return app.Find("id:lightbox-picture").Image.Source }
	waitUntil(t, app, "the animation to show", func() bool {
		return app.Exists("id:lightbox-picture") && len(picture().Data) > 0
	})
	if src := picture(); !bytes.Equal(src.Data, anim) || src.Pixels != nil {
		t.Fatalf("stage shows %d bytes, pixels %v; want the animation's own bytes to play", len(src.Data), src.Pixels)
	}

	// Editing works on the first frame, and leaving it plays the animation again.
	waitUntil(t, app, "edit button visible", func() bool { return app.Exists("label:Edit image") })
	app.Press("label:Edit image")
	waitUntil(t, app, "the first frame to show for editing", func() bool { return picture().Pixels != nil })
	if b := picture().Pixels.Bounds(); b.Dx() != 4 || b.Dy() != 2 {
		t.Fatalf("editing shows a %dx%d frame, want the 4x2 first frame", b.Dx(), b.Dy())
	}
	app.Key("escape")
	waitUntil(t, app, "the animation to play again", func() bool { return len(picture().Data) > 0 })
}

func TestLightboxShowsStillPictureAsPixels(t *testing.T) {
	a, app, _ := newLightboxFullscreenApp(t, core.Environment{OS: core.OSLinux})
	a.lightbox.Set(&lightboxTarget{Data: lightboxTestGIF(t, 1), DataKey: "still-test", MIME: "image/gif"})
	waitUntil(t, app, "the picture to show", func() bool {
		return app.Exists("id:lightbox-picture") && app.Find("id:lightbox-picture").Image.Source.Pixels != nil
	})
	if src := app.Find("id:lightbox-picture").Image.Source; len(src.Data) > 0 {
		t.Fatalf("a one-frame GIF shows as %d encoded bytes, want its pixels", len(src.Data))
	}
}
