// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"time"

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

func deviceChoices(cx *core.Scope, devices []deviceOption, selected func() string, choose func(string)) []dropdownItem {
	items := []dropdownItem{radioChoice(func() string { return locales.CallSystemDefault(cx) },
		func() bool { return selected() == "" }, func() { choose("") })}
	for _, d := range devices {
		items = append(items, radioChoice(func() string { return d.Name },
			func() bool { return selected() == d.ID }, func() { choose(d.ID) }))
	}
	return items
}

func (a *App) callInputMenu(cx *core.Scope, inputs []microphone.Device) dropdownItem {
	if isMobilePlatform(cx) {
		group := dropdownItem{key: "route", label: func() string { return locales.CallAudio(cx) }}
		for _, o := range routeOptions(cx, audio.OutputDevices(cx)) {
			group.submenu = append(group.submenu, radioChoice(func() string { return o.Name },
				func() bool { return a.activeCall.Get().OutputRoute == o.Route }, func() {
					go func() {
						if err := a.calls.SetOutputRoute(o.Route); err != nil {
							log.Warn().Err(err).Stringer("route", o.Route).Msg("Failed to switch the call's audio route")
						}
					}()
				}))
		}
		return group
	}
	return dropdownItem{key: "microphone", label: func() string { return locales.CallMicrophone(cx) },
		submenu: deviceChoices(cx, inputOptions(cx, inputs), func() string { return a.callPrefs.Get().InputDevice },
			func(id string) { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.InputDevice = id }) })}
}

func (a *App) callDeviceItems(cx *core.Scope, inputs []microphone.Device, cameras []camera.Device, video bool) []dropdownItem {
	items := []dropdownItem{a.callInputMenu(cx, inputs)}
	if !isMobilePlatform(cx) {
		items = append(items, dropdownItem{key: "speaker", label: func() string { return locales.CallSpeaker(cx) },
			submenu: deviceChoices(cx, outputOptions(cx, audio.OutputDevices(cx)), func() string { return a.callPrefs.Get().OutputDevice },
				func(id string) { a.applyCallDevices(cx, func(p *config.CallPrefs) { p.OutputDevice = id }) })})
	}
	if video {
		items = append(items, dropdownItem{key: "camera", label: func() string { return locales.SettingsCamera(cx) },
			submenu: deviceChoices(cx, cameraOptions(cx, cameras), func() string { return a.callPrefs.Get().CameraDevice },
				func(id string) { a.applyCallCamera(cx, func(p *config.CallPrefs) { p.CameraDevice = id }) })})
	}
	return a.withCallSettings(cx, items)
}

func (a *App) withCallSettings(cx *core.Scope, items []dropdownItem) []dropdownItem {
	return append(items, dropdownItem{separator: true}, dropdownItem{icon: lucide.Settings,
		label: func() string { return locales.CallSettings(cx) }, onSelect: func() { a.openSettingsTab("voice") }})
}

// Adw shows device groups inline under headings, native menus as submenus.
func (a *App) adwCallDeviceRows(cx *core.Scope, items []dropdownItem) core.Node {
	var rows core.Group
	for _, item := range items {
		if item.submenu == nil {
			rows = append(rows, a.adwMenuRows(cx, []dropdownItem{item})...)
			continue
		}
		if len(rows) > 0 {
			rows = append(rows, a.adwContextMenuSeparator())
		}
		rows = append(rows, a.adwContextMenuHeading(item.label))
		rows = append(rows, a.adwMenuRows(cx, item.submenu)...)
	}
	return rows
}

func (a *App) callMicMenu(cx *core.Scope, mic core.Node, onOpenChange func(bool)) core.Node {
	if nativeDesktopMenu(cx) {
		return nativeContextMenu(cx, mic, func() []dropdownItem {
			return a.withCallSettings(cx, a.callInputMenu(cx, microphone.Devices()).submenu)
		}, onOpenChange)
	}
	inputs := core.NewSignalFunc(cx, []microphone.Device(nil), slices.Equal[[]microphone.Device])
	return a.adwContextMenu(core.Style{}, func(open bool, _ base.Reason) {
		if open && !isMobilePlatform(cx) {
			inputs.Set(microphone.Devices())
		}
		if onOpenChange != nil {
			onOpenChange(open)
		}
	}, mic, core.Dynamic(func(cx *core.Scope) core.Node {
		return a.adwCallDeviceRows(cx, a.withCallSettings(cx, []dropdownItem{a.callInputMenu(cx, inputs.Get())}))
	}))
}

func (a *App) callDevicesDropdown(cx *core.Scope, stage bool, onOpenChange func(bool)) core.Node {
	align, testID := core.AlignStart, "call-devices"
	if stage {
		align, testID = core.AlignCenter, "call-stage-devices"
	}
	if nativeDesktopMenu(cx) {
		return callControlButton(cx, a.nativeCallDevicesButton(cx, testID, onOpenChange, camera.Devices), stage)
	}
	label := func() string { return locales.CallDevices(cx) }
	trigger := callControlButton(cx, a.adwIconButtonFunc(cx, lucide.Settings2, label, nil, nil), stage)
	inputs := core.NewSignalFunc(cx, []microphone.Device(nil), slices.Equal[[]microphone.Device])
	cameras := core.NewSignalFunc(cx, []camera.Device(nil), slices.Equal[[]camera.Device])
	video := core.NewMemo(cx, func() bool { return a.activeCall.Get().Capabilities.Video })
	menu := a.adwDropdownMenu(core.Style{}, align, label, testID, trigger, core.Dynamic(func(cx *core.Scope) core.Node {
		return a.adwCallDeviceRows(cx, a.callDeviceItems(cx, inputs.Get(), cameras.Get(), video.Get()))
	}))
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

// A native popup takes one snapshot. Give device discovery a bounded head start
// so a slow camera driver cannot block microphone, speaker or settings access.
const callCameraMenuWait = 500 * time.Millisecond

func (a *App) nativeCallDevicesButton(cx *core.Scope, testID string, onOpenChange func(bool), listCameras func(*core.Scope, func([]camera.Device, error))) core.View {
	ref := &core.Ref{}
	pending := core.NewSignal(cx, false)
	var stop func() bool
	var generation int
	setOpen := func(open bool) {
		if onOpenChange != nil && !cx.Disposed() {
			onOpenChange(open)
		}
	}
	cancel := func() {
		if stop != nil && stop() {
			pending.Set(false)
			setOpen(false)
		}
	}
	press := func() {
		cancel()
		generation++
		request := generation
		room, invite := a.selectedRoom.Get(), a.selectedInvite.Get()
		call := a.activeCall.Get()
		show := func(devices []camera.Device) {
			pending.Set(false)
			box, ok := ref.Bounds()
			st := a.activeCall.Get()
			sameCall := st.Active() && st.RoomID == call.RoomID && st.AccountKey == call.AccountKey
			if !ok || !sameCall || room != a.selectedRoom.Get() || invite != a.selectedInvite.Get() {
				setOpen(false)
				return
			}
			items := a.callDeviceItems(cx, microphone.Devices(), devices, st.Capabilities.Video)
			cx.PopupMenuBelow(nativeMenuItems(items), box, func() {
				if request == generation {
					setOpen(false)
				}
			})
		}
		setOpen(true)
		if !call.Capabilities.Video {
			show(nil)
			return
		}
		pending.Set(true)
		timeout := cx.AfterFunc(callCameraMenuWait, func() { show(nil) })
		stop = timeout
		listCameras(cx, func(devices []camera.Device, err error) {
			// Only the still-pending request can stop its timer.
			if !timeout() {
				return
			}
			if err != nil {
				devices = nil
			}
			show(devices)
		})
	}
	button := a.adwIconButtonFunc(cx, lucide.Settings2, func() string { return locales.CallDevices(cx) }, nil, press)
	button.TestID, button.Ref, button.OnFocusOut = testID, ref, cancel
	button.Busy = pending.Get
	button.Children = append(button.Children, core.Show{When: pending.Get, Then: func(*core.Scope) core.Node {
		return core.Overlay{Anchor: ref, OnCancel: cancel, OnPressOutside: func(core.Point) { cancel() }}
	}})
	return button
}
