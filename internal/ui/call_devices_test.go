// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func withScope(t *testing.T, fn func(cx *core.Scope)) {
	t.Helper()
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		fn(cx)
		return core.View{}
	})
}

func TestInputOptionsPutVirtualDevicesLast(t *testing.T) {
	withScope(t, func(cx *core.Scope) {
		got := inputOptions(cx, []microphone.Device{
			{ID: "zoom", Name: "ZoomAudioDevice", Kind: audio.DeviceVirtual},
			{ID: "mac", Name: "MacBook Air Microphone", Kind: audio.DeviceBuiltIn},
			{ID: "phone", Name: "Titanium Microphone"},
			{ID: "android", Kind: audio.DeviceBuiltIn},
		})
		want := []deviceOption{
			{"mac", "MacBook Air Microphone"}, {"phone", "Titanium Microphone"}, {"android", "Built-in microphone"}, {"zoom", "ZoomAudioDevice"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("inputOptions = %v, want %v", got, want)
		}
	})
}

func TestCameraOptionsNameUnnamedCameras(t *testing.T) {
	withScope(t, func(cx *core.Scope) {
		got := cameraOptions(cx, []camera.Device{
			{ID: "0", Facing: camera.FacingBack, Default: true},
			{ID: "1", Facing: camera.FacingFront},
			{ID: "5", Facing: camera.FacingExternal},
			{ID: "6", Facing: camera.FacingExternal},
			{ID: "/dev/video0", Name: "Integrated Camera", Facing: camera.FacingFront},
		})
		want := []deviceOption{
			{"0", "Back camera"}, {"1", "Front camera"}, {"5", "External camera 1"}, {"6", "External camera 2"}, {"/dev/video0", "Integrated Camera"},
		}
		if !slices.Equal(got, want) {
			t.Errorf("cameraOptions = %v, want %v", got, want)
		}
	})
}
