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
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "front" || opts.Width != 640 || opts.Height != 360 || opts.FPS != 30 {
		t.Fatalf("camera options: %+v", opts)
	}
	if !app.CameraStreaming() {
		t.Fatal("camera not started")
	}
	k.ctl.update(func(st *state.ActiveCall) { st.Phase = state.CallReconnecting })
	k.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Device: "front", Height: 360, FPS: 30}, failed)
	waitFor(t, "camera release", func() bool { app.Settle(); return !app.CameraStreaming() && !k.ctl.State().CameraPending })
}
