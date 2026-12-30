// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// deviceOption is a device a menu or settings row offers to pick.
type deviceOption struct{ ID, Name string }

// routeOption is where a call on a phone can play.
type routeOption struct {
	Route audio.OutputRoute
	Name  string
}

// deviceChoice returns the input and output devices p picks. Phones pick
// none: a call picks its route there, and the system its devices.
func (a *App) deviceChoice(p config.CallPrefs) (input, output string) {
	if isMobilePlatform(a.rootCx) {
		return "", ""
	}
	return p.InputDevice, p.OutputDevice
}

func inputOptions(cx *core.Scope, devices []microphone.Device) []deviceOption {
	opts := make([]deviceOption, 0, len(devices))
	for _, virtual := range []bool{false, true} {
		for _, d := range devices {
			if (d.Kind == audio.DeviceVirtual) == virtual {
				opts = append(opts, deviceOption{ID: d.ID, Name: inputName(cx, d)})
			}
		}
	}
	return numberRepeats(cx, opts)
}

func outputOptions(cx *core.Scope, devices []audio.OutputDevice) []deviceOption {
	opts := make([]deviceOption, 0, len(devices))
	for _, virtual := range []bool{false, true} {
		for _, d := range devices {
			if (d.Kind == audio.DeviceVirtual) == virtual {
				opts = append(opts, deviceOption{ID: d.ID, Name: outputName(cx, d)})
			}
		}
	}
	return numberRepeats(cx, opts)
}

func cameraOptions(cx *core.Scope, devices []camera.Device) []deviceOption {
	opts := make([]deviceOption, 0, len(devices))
	for _, d := range devices {
		opts = append(opts, deviceOption{ID: string(d.ID), Name: cameraName(cx, d)})
	}
	return numberRepeats(cx, opts)
}

// routeOptions lists where a call can play on a phone: the earpiece, or the
// wired headset that takes its place, the speaker and a Bluetooth headset,
// those outputs lists. iOS lists none, so only its speaker is offered beside
// the system's choice, which is the earpiece or a connected headset there.
func routeOptions(cx *core.Scope, outputs []audio.OutputDevice) []routeOption {
	var handset, bluetooth *audio.OutputDevice
	speaker := len(outputs) == 0
	for i := range outputs {
		d := &outputs[i]
		switch d.Kind {
		case audio.DeviceWired, audio.DeviceUSB:
			if handset == nil || handset.Kind == audio.DeviceEarpiece {
				handset = d
			}
		case audio.DeviceEarpiece:
			if handset == nil {
				handset = d
			}
		case audio.DeviceBuiltIn:
			speaker = true
		case audio.DeviceBluetooth:
			if bluetooth == nil {
				bluetooth = d
			}
		}
	}
	opts := []routeOption{{Route: audio.OutputRouteDefault, Name: locales.CallSystemDefault(cx)}}
	if handset != nil {
		opts = append(opts, routeOption{Route: audio.OutputRouteEarpiece, Name: outputName(cx, *handset)})
	}
	if speaker {
		opts = append(opts, routeOption{Route: audio.OutputRouteSpeaker, Name: locales.CallSpeaker(cx)})
	}
	if bluetooth != nil {
		opts = append(opts, routeOption{Route: audio.OutputRouteBluetooth, Name: outputName(cx, *bluetooth)})
	}
	return opts
}

func inputName(cx *core.Scope, d microphone.Device) string {
	if d.Name != "" {
		return d.Name
	}
	switch d.Kind {
	case audio.DeviceBuiltIn:
		return locales.CallBuiltInMicrophone(cx)
	case audio.DeviceWired:
		return locales.CallHeadsetMicrophone(cx)
	case audio.DeviceUSB:
		return locales.CallUSBMicrophone(cx)
	case audio.DeviceBluetooth:
		return locales.CallBluetoothHeadset(cx)
	}
	return locales.CallMicrophone(cx)
}

func outputName(cx *core.Scope, d audio.OutputDevice) string {
	if d.Name != "" {
		return d.Name
	}
	switch d.Kind {
	case audio.DeviceEarpiece:
		return locales.CallEarpiece(cx)
	case audio.DeviceWired:
		return locales.CallWiredHeadphones(cx)
	case audio.DeviceUSB:
		return locales.CallUSBAudio(cx)
	case audio.DeviceBluetooth:
		return locales.CallBluetooth(cx)
	}
	return locales.CallSpeaker(cx)
}

func cameraName(cx *core.Scope, d camera.Device) string {
	if d.Name != "" {
		return d.Name
	}
	switch d.Facing {
	case camera.FacingFront:
		return locales.CallFrontCamera(cx)
	case camera.FacingBack:
		return locales.CallBackCamera(cx)
	case camera.FacingExternal:
		return locales.CallExternalCamera(cx)
	}
	return locales.SettingsCamera(cx)
}

// numberRepeats numbers the options that share a name, such as two
// external cameras the system names alike.
func numberRepeats(cx *core.Scope, opts []deviceOption) []deviceOption {
	count := map[string]int{}
	for _, o := range opts {
		count[o.Name]++
	}
	seen := map[string]int{}
	for i, o := range opts {
		if count[o.Name] > 1 {
			seen[o.Name]++
			opts[i].Name = locales.CallDeviceNumbered(cx, o.Name, strconv.Itoa(seen[o.Name]))
		}
	}
	return opts
}

func optionName(opts []deviceOption, id string) (string, bool) {
	for _, o := range opts {
		if o.ID == id {
			return o.Name, true
		}
	}
	return "", false
}
