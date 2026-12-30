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

func TestRouteOptionsFollowThePhonesOutputs(t *testing.T) {
	earpiece := audio.OutputDevice{ID: "1", Kind: audio.DeviceEarpiece}
	speaker := audio.OutputDevice{ID: "2", Kind: audio.DeviceBuiltIn, Default: true}
	buds := audio.OutputDevice{ID: "7:AA", Name: "Pixel Buds", Kind: audio.DeviceBluetooth}
	wired := audio.OutputDevice{ID: "4", Kind: audio.DeviceWired}
	for _, c := range []struct {
		name    string
		outputs []audio.OutputDevice
		want    []routeOption
	}{
		{"phone", []audio.OutputDevice{earpiece, speaker}, []routeOption{
			{audio.OutputRouteDefault, "System default"}, {audio.OutputRouteEarpiece, "Earpiece"}, {audio.OutputRouteSpeaker, "Speaker"}}},
		{"headset in place of the earpiece", []audio.OutputDevice{earpiece, speaker, wired, buds}, []routeOption{
			{audio.OutputRouteDefault, "System default"}, {audio.OutputRouteEarpiece, "Wired headphones"}, {audio.OutputRouteSpeaker, "Speaker"}, {audio.OutputRouteBluetooth, "Pixel Buds"}}},
		{"iOS lists none", nil, []routeOption{
			{audio.OutputRouteDefault, "System default"}, {audio.OutputRouteSpeaker, "Speaker"}}},
	} {
		withScope(t, func(cx *core.Scope) {
			if got := routeOptions(cx, c.outputs); !slices.Equal(got, c.want) {
				t.Errorf("%s: routeOptions = %v, want %v", c.name, got, c.want)
			}
		})
	}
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
