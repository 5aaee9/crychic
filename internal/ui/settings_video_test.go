// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/camera"
)

func TestVideoSettingsPreview(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	app.SetCameraDevices(camera.Device{ID: "front", Name: "Front", Default: true}, camera.Device{ID: "usb", Name: "USB"})
	a.openSettingsTab("voice")
	app.Settle()
	if app.CameraStreaming() {
		t.Fatal("opening settings started the camera")
	}
	choose := func(id, value string) {
		t.Helper()
		app.Press("id:" + id)
		app.Settle()
		app.Press("role:menu >> text:" + value)
		app.Settle()
	}
	choose("camera-device", "USB")
	choose("calls.camera_height", "360p")
	choose("calls.screen_fps", "60 FPS")
	app.Press("role:button Preview")
	app.Settle()
	if opts, ok := app.CameraOptions(); !ok || opts.Device != "usb" || opts.Width != 640 || opts.Height != 360 || opts.FPS != 30 {
		t.Fatalf("preview: %+v", opts)
	}
	app.EmitCameraFrame(camera.Frame{})
	app.Settle()
	app.Find("id:camera-preview")
	app.Find("role:button Stop preview")
	choose("calls.camera_fps", "60 FPS")
	if opts, _ := app.CameraOptions(); opts.FPS != 60 || !app.CameraStreaming() {
		t.Fatalf("updated preview: %+v", opts)
	}
	if opts := a.screenVideoOptions(); opts.Height != 1440 || opts.FPS != 60 {
		t.Fatalf("screen: %+v", opts)
	}
	app.InterruptCamera(camera.ErrDenied)
	app.Settle()
	if app.Exists("id:camera-preview") || !app.Exists("role:button Preview") {
		t.Fatal("preview still enabled after camera access revoked")
	}
	app.Press("role:button Preview")
	app.Settle()
	if !app.CameraStreaming() {
		t.Fatal("preview did not restart")
	}
	a.settingsOpen.Set(false)
	app.Settle()
	if app.CameraStreaming() {
		t.Fatal("closing settings left camera running")
	}
}
