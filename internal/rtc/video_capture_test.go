// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/rs/zerolog"
	"testing"
)

func captureTestCall(t *testing.T) (*nsgotest.App, *call) {
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { scope = cx; return core.View{} })
	app.SetCameraDevices(camera.Device{ID: "front", Default: true})
	ctx, cancel := context.WithCancel(t.Context())
	c := NewController(zerolog.Nop())
	k := &call{cx: scope, ctx: ctx, cancel: cancel, session: &calls.CallSession{MemberID: "a"}, ctl: c}
	c.call = k
	c.st.Phase = state.CallConnected
	t.Cleanup(cancel)
	return app, k
}
func TestScreenCaptureOptions(t *testing.T) {
	app, k := captureTestCall(t)
	opts := VideoOptions{Height: 360, FPS: 30, Audio: true}
	failed := func() { t.Error("screen capture failed") }
	k.ctl.ToggleVideo(state.CallStreamScreen, opts, failed)
	app.Settle()
	if picked, ok := app.ScreenCapturePickOptions(); !ok || picked.FPS != 30 || !picked.Audio || !picked.ExcludeSelf {
		t.Fatalf("picker options: %+v", picked)
	}
	k.ctl.ToggleVideo(state.CallStreamScreen, opts, failed)
	waitFor(t, "screen release", func() bool { app.Settle(); return !k.ctl.State().ScreenPending })
}

func TestScreenCaptureRestoreToken(t *testing.T) {
	app, k := captureTestCall(t)
	failed := func() { t.Error("screen capture failed") }
	for _, tt := range []struct {
		height, edge int
		want, next   string
	}{
		{1080, 1920, "", "first"},
		{0, 0, "first", "second"},
		{1080, 1920, "second", "third"},
	} {
		k.ctl.ToggleVideo(state.CallStreamScreen, VideoOptions{Height: tt.height, FPS: 30}, failed)
		app.Settle()
		picked, ok := app.ScreenCapturePickOptions()
		if !ok || picked.MaxWidth != tt.edge || picked.MaxHeight != tt.edge || picked.FPS != 30 ||
			picked.Persist != screencapture.PersistApplication || picked.RestoreToken != tt.want || picked.OnRestoreToken == nil {
			t.Fatalf("height %d: picker options: %+v", tt.height, picked)
		}
		picked.OnRestoreToken(tt.next)
		k.ctl.StopVideo(state.CallStreamScreen)
		waitFor(t, "screen release", func() bool { app.Settle(); return !k.ctl.State().ScreenPending })
	}
}

func TestStopScreenVideo(t *testing.T) {
	app, k := captureTestCall(t)
	idle := func() bool {
		app.Settle()
		st := k.ctl.State()
		return !st.ScreenSharing && !st.ScreenPending
	}
	k.ctl.StopVideo(state.CallStreamScreen)
	if !idle() {
		t.Fatal("stopping an idle screen started capture")
	}
	if _, ok := app.ScreenCapturePickOptions(); ok {
		t.Fatal("stopping an idle screen opened the picker")
	}

	k.ctl.ToggleVideo(state.CallStreamScreen, VideoOptions{Height: 360, FPS: 30}, func() {
		t.Error("unexpected screen capture error")
	})
	if idle() {
		t.Fatal("screen capture did not start")
	}
	k.ctl.StopVideo(state.CallStreamScreen)
	waitFor(t, "screen release", idle)
	k.ctl.StopVideo(state.CallStreamScreen)
	if !idle() {
		t.Fatal("repeated stop restarted screen capture")
	}
}

func TestCaptureCancellation(t *testing.T) {
	app, k := captureTestCall(t)
	failed := func() { t.Error("unexpected capture error") }
	app.SetScreenCapturePickError(screencapture.ErrCancelled)
	k.ctl.ToggleVideo(state.CallStreamScreen, VideoOptions{Height: 720, FPS: 15}, failed)
	waitFor(t, "cancelled picker", func() bool { app.Settle(); return !k.ctl.State().ScreenPending })
	k.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Device: "front", Height: 360, FPS: 30}, failed)
	app.Settle()
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "front" || opts.Width != 640 || opts.Height != 360 || opts.FPS != 30 || opts.Format != camera.FormatNV12 {
		t.Fatalf("camera options: %+v", opts)
	}
	if !app.CameraStreaming() {
		t.Fatal("camera not started")
	}
	k.ctl.update(func(st *state.ActiveCall) { st.Phase = state.CallReconnecting })
	k.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Device: "front", Height: 360, FPS: 30}, failed)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}

func TestCameraFrameAppliesRotationAndMirror(t *testing.T) {
	app, k := captureTestCall(t)
	failed := func() { t.Error("unexpected camera error") }
	k.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Device: "front", Height: 360, FPS: 1}, failed)
	app.Settle()

	k.video.Lock()
	cap := k.video.local[state.CallStreamCamera]
	k.video.Unlock()
	if cap == nil {
		t.Fatal("camera capture not registered")
	}

	// 1. 4x2 NV12 frame rotated 90° clockwise -> 2x4 NV12 frame; Mirrored ignored.
	const w, h = 4, 2
	nvData := []byte{
		// Y (4x2): row 0 = 10..13, row 1 = 20..23
		10, 11, 12, 13,
		20, 21, 22, 23,
		// UV (2x1 pairs): (100,110) (120,130)
		100, 110, 120, 130,
	}
	app.EmitCameraFrame(camera.Frame{
		Format: camera.FormatNV12,
		Width:  w,
		Height: h,
		Stride: w,
		Planes: []camera.Plane{
			{Offset: 0, Stride: w, Rows: h},
			{Offset: w * h, Stride: w, Rows: h / 2},
		},
		Data:     nvData,
		Rotation: 90,
		Mirrored: true,
	})
	got := <-cap.frames
	if !got.isNV12() || got.nv12.Width != h || got.nv12.Height != w {
		t.Fatalf("rotated NV12 frame = %+v, want 2x4 NV12", got.nv12)
	}
	if got.nv12.Y[0] != 20 || got.nv12.Y[1] != 10 {
		t.Fatalf("rotated NV12 top row Y = %v, want [20 10]", got.nv12.Y[:2])
	}
	if got.nv12.UV[0] != 100 || got.nv12.UV[1] != 110 || got.nv12.UV[2] != 120 || got.nv12.UV[3] != 130 {
		t.Fatalf("rotated NV12 UV = %v, want [100 110 120 130]", got.nv12.UV)
	}

	// 2. 4x2 BGRA fallback frame also rotates 90° clockwise -> 2x4 BGRA frame.
	data := make([]byte, w*h*4)
	// BGRA: blue = (255, 0, 0, 255), red = (0, 0, 255, 255)
	data[0], data[3] = 255, 255
	data[w*4+2], data[w*4+3] = 255, 255

	app.EmitCameraFrame(camera.Frame{
		Format:   camera.FormatBGRA,
		Width:    w,
		Height:   h,
		Stride:   w * 4,
		Data:     data,
		Rotation: 90,
		Mirrored: true,
	})
	got = <-cap.frames
	if got.isNV12() || got.bgra.Width != h || got.bgra.Height != w {
		t.Fatalf("rotated BGRA frame size = %dx%d, want %dx%d", got.bgra.Width, got.bgra.Height, h, w)
	}
	if got.bgra.Pix[2] != 255 || got.bgra.Pix[4] != 255 {
		t.Fatalf("rotated BGRA top row = %v, want red at (0,0) and blue at (1,0)", got.bgra.Pix[:8])
	}

	k.ctl.StopVideo(state.CallStreamCamera)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}

func TestSetCameraSwitchesActiveDevice(t *testing.T) {
	app, k := captureTestCall(t)
	app.SetCameraDevices(
		camera.Device{ID: "front", Name: "Front", Default: true},
		camera.Device{ID: "back", Name: "Back"},
		camera.Device{ID: "usb", Name: "USB"},
	)
	failed := func() { t.Error("unexpected camera error") }

	// Changing camera while camera is off must not start streaming.
	k.ctl.SetCamera(VideoOptions{Device: "back", Height: 360, FPS: 30}, failed)
	app.Settle()
	if app.CameraStreaming() {
		t.Fatal("SetCamera started camera when it was off")
	}

	// Start camera on "front".
	front := VideoOptions{Device: "front", Height: 360, FPS: 30}
	k.ctl.ToggleVideo(state.CallStreamCamera, front, failed)
	app.Settle()
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "front" || opts.Height != 360 || opts.FPS != 30 {
		t.Fatalf("initial camera options: %+v", opts)
	}
	k.video.Lock()
	firstCap := k.video.local[state.CallStreamCamera]
	k.video.Unlock()

	// Identical options are a no-op and keep the same capture.
	k.ctl.SetCamera(front, failed)
	app.Settle()
	k.video.Lock()
	sameCap := k.video.local[state.CallStreamCamera]
	k.video.Unlock()
	if sameCap != firstCap {
		t.Fatal("SetCamera with identical options restarted capture")
	}

	// Rapidly switching front -> back -> usb settles cleanly on usb.
	k.ctl.SetCamera(VideoOptions{Device: "back", Height: 720, FPS: 15}, failed)
	k.ctl.SetCamera(VideoOptions{Device: "usb", Height: 720, FPS: 15}, failed)
	app.Settle()
	if !app.CameraStreaming() {
		t.Fatal("camera stopped after SetCamera")
	}
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "usb" || opts.Width != 1280 || opts.Height != 720 || opts.FPS != 15 {
		t.Fatalf("switched camera options: %+v", opts)
	}
	k.video.Lock()
	activeCap := k.video.local[state.CallStreamCamera]
	k.video.Unlock()
	if activeCap == nil || activeCap == firstCap {
		t.Fatalf("active capture did not update after SetCamera")
	}

	// Wait for the previous capture's goroutine to finish and ensure it didn't clear activeCap.
	select {
	case <-firstCap.done:
	case <-t.Context().Done():
		t.Fatal("first capture did not exit")
	}
	k.video.Lock()
	stillActive := k.video.local[state.CallStreamCamera]
	k.video.Unlock()
	if stillActive != activeCap {
		t.Fatal("exiting capture cleared its replacement")
	}

	k.ctl.StopVideo(state.CallStreamCamera)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}

func TestSetCameraSurvivesTransientMenuScopeDisposal(t *testing.T) {
	var (
		rootScope *core.Scope
		menuOpen  *core.Signal[bool]
		onPick    func()
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		menuOpen = core.NewSignal(cx, false)
		return core.Show{
			When: menuOpen.Get,
			Then: func(*core.Scope) core.Node {
				return core.View{
					TestID:  "camera-menu-item",
					Style:   core.Style{Height: core.Pt(40)},
					OnPress: func(core.PressEvent) { onPick() },
				}
			},
		}
	})
	app.SetCameraDevices(
		camera.Device{ID: "front", Name: "Front", Default: true},
		camera.Device{ID: "back", Name: "Back"},
	)
	ctx, cancel := context.WithCancel(t.Context())
	c := NewController(zerolog.Nop())
	k := &call{cx: rootScope, ctx: ctx, cancel: cancel, session: &calls.CallSession{MemberID: "a"}, ctl: c}
	c.call = k
	c.st.Phase = state.CallConnected
	t.Cleanup(cancel)

	failed := func() { t.Error("unexpected camera error") }
	k.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Device: "front", Height: 360, FPS: 30}, failed)
	app.Settle()

	onPick = func() {
		k.ctl.SetCamera(VideoOptions{Device: "back", Height: 360, FPS: 30}, failed)
		menuOpen.Set(false)
	}
	app.Post(func() { menuOpen.Set(true) })
	app.Settle()
	app.Press("id:camera-menu-item")
	app.Settle()

	if !app.CameraStreaming() {
		t.Fatal("camera stopped when transient menu scope was disposed")
	}
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "back" {
		t.Fatalf("camera options after menu close = %+v, want back", opts)
	}

	k.ctl.StopVideo(state.CallStreamCamera)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}
