// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/rs/zerolog/log"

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

func (a *App) callMicMenu(cx *core.Scope, mic core.Node, onOpenChange func(bool)) core.Node {
	inputs := core.NewSignalFunc(cx, []microphone.Device(nil), slices.Equal[[]microphone.Device])
	return a.adwContextMenu(core.Style{}, func(open bool, _ base.Reason) {
		if open && !isMobilePlatform(cx) {
			inputs.Set(microphone.Devices())
		}
		if onOpenChange != nil {
			onOpenChange(open)
		}
	}, mic, append(a.callAudioItems(cx, inputs.Get, false),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.CallSettings(cx) }, func() { a.openSettingsTab("voice") }),
	)...)
}

func (a *App) callDevicesDropdown(cx *core.Scope, stage bool, onOpenChange func(bool)) core.Node {
	align, testID := core.AlignStart, "call-devices"
	if stage {
		align, testID = core.AlignCenter, "call-stage-devices"
	}
	label := func() string { return locales.CallDevices(cx) }
	trigger := a.adwIconButtonFunc(cx, lucide.Settings2, label, nil, nil)
	inputs := core.NewSignalFunc(cx, []microphone.Device(nil), slices.Equal[[]microphone.Device])
	cameras := core.NewSignalFunc(cx, []camera.Device(nil), slices.Equal[[]camera.Device])
	video := core.NewMemo(cx, func() bool { return a.activeCall.Get().Capabilities.Video })
	children := a.callAudioItems(cx, inputs.Get, true)
	children = append(children, core.Show{
		When: video.Get,
		Then: func(cx *core.Scope) core.Node {
			return core.Group{
				a.adwContextMenuSeparator(),
				a.adwContextMenuHeading(func() string { return locales.SettingsCamera(cx) }),
				a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
					func() bool { return a.callPrefs.Get().CameraDevice == "" },
					func() { a.applyCallCamera(cx, func(p *config.CallPrefs) { p.CameraDevice = "" }) }),
				core.Each(func() []deviceOption { return cameraOptions(cx, cameras.Get()) }, func(o deviceOption) string { return o.ID },
					func(cx *core.Scope, item func() deviceOption, _ func() int) core.Node {
						return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
							func() bool { return a.callPrefs.Get().CameraDevice == item().ID },
							func() {
								devID := item().ID
								a.applyCallCamera(cx, func(p *config.CallPrefs) { p.CameraDevice = devID })
							})
					}),
			}
		},
	})
	children = append(children,
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.CallSettings(cx) }, func() { a.openSettingsTab("voice") }),
	)

	menu := a.adwDropdownMenu(core.Style{}, align, label, testID, trigger, children...)
	var refresh int
	menu.OnOpenChange = func(open bool, _ base.Reason) {
		refresh++
		if open && !isMobilePlatform(cx) {
			inputs.Set(microphone.Devices())
		}
		if open && video.Get() {
			request := refresh
			camera.Devices(cx, func(devices []camera.Device, err error) {
				if request == refresh && err == nil {
					cameras.Set(devices)
				}
			})
		}
		if onOpenChange != nil {
			onOpenChange(open)
		}
	}
	return menu
}

// callAudioItems are the menu items that pick a call's audio: on a desktop
// its microphone, and its speaker withOutput; on a phone where it plays.
func (a *App) callAudioItems(cx *core.Scope, inputs func() []microphone.Device, withOutput bool) []core.Node {
	if isMobilePlatform(cx) {
		return []core.Node{
			a.adwContextMenuHeading(func() string { return locales.CallAudio(cx) }),
			core.Each(func() []routeOption { return routeOptions(cx, audio.OutputDevices(cx)) },
				func(o routeOption) audio.OutputRoute { return o.Route },
				func(cx *core.Scope, item func() routeOption, _ func() int) core.Node {
					return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
						func() bool { return a.activeCall.Get().OutputRoute == item().Route },
						func() {
							route := item().Route
							go func() {
								if err := a.calls.SetOutputRoute(route); err != nil {
									log.Warn().Err(err).Stringer("route", route).Msg("Failed to switch the call's audio route")
								}
							}()
						})
				}),
		}
	}
	items := []core.Node{
		a.adwContextMenuHeading(func() string { return locales.CallMicrophone(cx) }),
		a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
			func() bool { return a.callPrefs.Get().InputDevice == "" },
			func() { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = "" }) }),
		core.Each(func() []deviceOption { return inputOptions(cx, inputs()) }, func(o deviceOption) string { return o.ID },
			func(cx *core.Scope, item func() deviceOption, _ func() int) core.Node {
				return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
					func() bool { return a.callPrefs.Get().InputDevice == item().ID },
					func() {
						devID := item().ID
						a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = devID })
					})
			}),
	}
	if !withOutput {
		return items
	}
	return append(items,
		a.adwContextMenuSeparator(),
		a.adwContextMenuHeading(func() string { return locales.CallSpeaker(cx) }),
		a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
			func() bool { return a.callPrefs.Get().OutputDevice == "" },
			func() { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.OutputDevice = "" }) }),
		core.Each(func() []deviceOption { return outputOptions(cx, audio.OutputDevices(cx)) }, func(o deviceOption) string { return o.ID },
			func(cx *core.Scope, item func() deviceOption, _ func() int) core.Node {
				return a.adwContextMenuRadioItemFunc(nil, func() string { return item().Name },
					func() bool { return a.callPrefs.Get().OutputDevice == item().ID },
					func() {
						devID := item().ID
						a.applyCallDevices(cx, func(p *config.CallPrefs) { p.OutputDevice = devID })
					})
			}),
	)
}
