// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestNativeCallDevicesRefreshAndSelect(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless platform menus")
	}
	for _, os := range []core.OS{core.OSMacOS, core.OSWindows} {
		t.Run(string(os), func(t *testing.T) {
			const room id.RoomID = "!call:example.org"
			st := state.NewStore()
			st.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@alice:example.org"}
			st.Rooms[room] = &state.Room{ID: room, Name: "Standup"}
			a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
			a.SetInitialRoom(room)
			mic := &nsgotest.Microphone{}
			app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 700), desktopEnv(os), nsgotest.MicrophoneInput(mic))
			app.Post(func() {
				a.activeCall.Set(state.ActiveCall{RoomID: room, Phase: state.CallConnected, StartedAt: time.Now(),
					Capabilities: state.CallCapabilities{Audio: true, Video: true}})
			})
			app.Settle()
			const trigger = "id:call-stage-devices"
			app.SetCameraDevices(camera.Device{ID: "front", Name: "Front"})
			app.Focus(trigger)
			app.Key("Enter")
			app.Settle()
			b := app.Find(trigger).Bounds()
			if want := (core.Point{X: b.Origin.X, Y: b.Origin.Y + b.Size.Height}); app.PopupAt != want {
				t.Fatalf("popup anchor = %v, want %v", app.PopupAt, want)
			}
			if !menuItemAt(t, app.PopupMenu, "Camera", "System default").Checked {
				t.Fatal("no default camera selection")
			}
			app.ChoosePopup("Camera", "Front")
			app.Settle()
			if got := a.callPrefs.GetUntracked().CameraDevice; got != "front" {
				t.Fatalf("camera = %q", got)
			}
			mic.SetDevices([]nsgotest.MicrophoneDevice{{ID: "usb", Name: "USB Mic"}})
			app.SetAudioOutputDevices([]core.AudioOutputDevice{{ID: "desk", Name: "Desk"}})
			app.SetCameraDevices(camera.Device{ID: "front", Name: "Front"}, camera.Device{ID: "usb", Name: "USB Cam"})
			app.Press(trigger)
			app.Settle()
			if !menuItemAt(t, app.PopupMenu, "Camera", "Front").Checked || menuItemAt(t, app.PopupMenu, "Camera", "USB Cam").Checked ||
				!menuItemAt(t, app.PopupMenu, "Speaker", "Desk").Radio || !menuItemAt(t, app.PopupMenu, "Microphone", "USB Mic").Radio {
				t.Fatal("device menu lost updated choices or selection")
			}
			app.ClosePopup()
			app.SetCameraDenied(true)
			app.Press(trigger)
			app.Settle()
			if got := menuLabels(menuItemAt(t, app.PopupMenu, "Camera").Items); len(got) != 1 || got[0] != "System default" {
				t.Fatalf("denied camera choices = %q", got)
			}
			app.ClosePopup()
			mic.SetDevices([]nsgotest.MicrophoneDevice{{ID: "headset", Name: "Headset"}})
			app.RightClick("id:call-stage >> label:Mute")
			if !menuItemAt(t, app.PopupMenu, "Headset").Radio {
				t.Fatal("quick microphone menu did not refresh")
			}
			app.ChoosePopup("Call settings")
			app.Settle()
			if !a.settingsOpen.GetUntracked() || a.settingsTab.GetUntracked() != "voice" {
				t.Fatal("call settings did not open the voice tab")
			}
		})
	}
}

func TestNativeCallDevicesPendingRefresh(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless platform menus")
	}
	const room id.RoomID = "!call:example.org"
	a := &App{}
	var mounted *core.Signal[bool]
	var results []func([]camera.Device, error)
	var open bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mounted = core.NewSignal(cx, true)
		a.selectedRoom = core.NewSignal(cx, room)
		a.selectedInvite = core.NewSignal(cx, id.RoomID(""))
		a.callPrefs = core.NewMemo(cx, func() config.CallPrefs { return config.CallPrefs{} })
		a.activeCall = core.NewSignalFunc(cx, state.ActiveCall{RoomID: room, Phase: state.CallConnected,
			Capabilities: state.CallCapabilities{Video: true}}, activeCallEqual)
		return core.Show{When: mounted.Get, Then: func(cx *core.Scope) core.Node {
			return a.nativeCallDevicesButton(cx, "devices", func(v bool) { open = v }, func(_ *core.Scope, done func([]camera.Device, error)) {
				results = append(results, done)
			})
		}}
	}, desktopEnv(core.OSWindows), nsgotest.MicrophoneInput(&nsgotest.Microphone{}))
	if len(results) != 0 {
		t.Fatal("enumerated cameras before opening")
	}
	app.Press("id:devices")
	app.Press("id:devices")
	if len(results) != 2 || !open {
		t.Fatal("second click did not start a fresh request")
	}
	app.Post(func() { results[0](nil, nil) })
	app.Settle()
	if len(app.PopupMenu) != 0 {
		t.Fatal("superseded request opened the menu")
	}
	app.Advance(callCameraMenuWait)
	if !menuItemAt(t, app.PopupMenu, "Microphone", "System default").Checked {
		t.Fatal("camera timeout blocked audio choices")
	}
	app.ClosePopup()
	app.Post(func() { results[1](nil, nil) })
	app.Settle()
	if open || len(app.PopupMenu) != 0 {
		t.Fatal("late result reopened a dismissed menu")
	}
	app.Press("id:devices")
	app.Post(func() { a.selectedRoom.Set("!other:example.org"); results[2](nil, nil) })
	app.Settle()
	if open || len(app.PopupMenu) != 0 {
		t.Fatal("camera refresh followed navigation")
	}
	app.Press("id:devices")
	app.Key("escape")
	app.Post(func() { results[3](nil, nil) })
	app.Advance(callCameraMenuWait)
	if open || len(app.PopupMenu) != 0 {
		t.Fatal("escape should cancel both the camera refresh and its timeout")
	}
	app.Press("id:devices")
	app.Post(func() { mounted.Set(false) })
	app.Settle()
	app.Post(func() { results[4](nil, nil) })
	app.Advance(callCameraMenuWait)
	if len(app.PopupMenu) != 0 {
		t.Fatal("camera refresh outlived its trigger")
	}
}
