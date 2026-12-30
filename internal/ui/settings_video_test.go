// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo/camera"

	"crychic/internal/locales"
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

	// A rotated RGBA frame is rotated upright before being shown; Mirrored is
	// intentionally ignored (see FIXME in settings_video.go).
	rgba := make([]byte, 4*2*4)
	rgba[0], rgba[3] = 255, 255         // (0,0) red -> (1,0) after 90° CW
	rgba[4*4+2], rgba[4*4+3] = 255, 255 // (0,1) blue -> (0,0) after 90° CW
	app.EmitCameraFrame(camera.Frame{
		Format:   camera.FormatRGBA,
		Width:    4,
		Height:   2,
		Stride:   16,
		Data:     rgba,
		Rotation: 90,
		Mirrored: true,
	})
	app.Settle()
	pixels := app.Find("id:camera-preview").Image.Source.Pixels
	if pixels == nil || pixels.Bounds().Dx() != 2 || pixels.Bounds().Dy() != 4 {
		t.Fatalf("oriented preview bounds = %v, want 2x4", pixels)
	}
	if got := pixels.RGBAAt(0, 0); got != (color.RGBA{0, 0, 255, 255}) {
		t.Fatalf("oriented preview (0,0) = %v, want blue", got)
	}
	if got := pixels.RGBAAt(1, 0); got != (color.RGBA{255, 0, 0, 255}) {
		t.Fatalf("oriented preview (1,0) = %v, want red", got)
	}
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

func TestScreenSharingSettingsHiddenWithoutScreenCapture(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	app.SetScreenCaptureSupported(false)
	a.openSettingsTab("voice")
	app.Settle()
	if app.Exists(`text:"Screen sharing"`) || app.Exists("id:calls.screen_fps") || app.Exists("role:switch Share system audio") {
		t.Fatal("screen sharing settings shown without screen capture")
	}
	requireSettingsUnlisted(t, a, locales.Messages.SettingsScreenSharing, locales.Messages.SettingsScreenAudio)
}

func TestScreenAudioSettingVisibilityAndToggle(t *testing.T) {
	a, app := newSettingsSearchTestApp(t)
	a.openSettingsTab("voice")
	app.Settle()
	if app.Find("role:switch Share system audio").Props.Checked {
		t.Fatal("screen audio should default to off")
	}
	app.Press("role:switch Share system audio")
	app.Settle()
	if !a.screenVideoOptions().Audio {
		t.Fatal("toggling Share system audio did not update screenVideoOptions")
	}
	app.SetScreenCaptureAudioSupported(false)
	a.openSettingsTab("appearance")
	app.Settle()
	a.openSettingsTab("voice")
	app.Settle()
	if app.Exists("role:switch Share system audio") {
		t.Fatal("screen audio switch should be hidden when unsupported")
	}
}
