// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/nsgo-dev/nsgo/screencapture"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// micMeterWidth is the microphone test meter's length.
const micMeterWidth core.Points = 160

// modifierKeys cannot be the push to talk key on their own.
var modifierKeys = []string{"shift", "ctrl", "alt", "meta", "escape"}

func (s *settingsState) voicePage(cx *core.Scope) core.Node {
	a := s.app
	prefs := a.callPrefs.Get
	update := a.setCallPrefs
	deviceName := func(id string, names map[string]string) string {
		if id == "" {
			return locales.CallSystemDefault(cx)
		}
		if n, ok := names[id]; ok {
			return n
		}
		return id
	}
	inputs := func(*core.Scope) map[string]string {
		out := map[string]string{}
		for _, d := range microphone.Devices() {
			out[d.ID] = d.Name
		}
		return out
	}
	outputs := func(cx *core.Scope) map[string]string {
		out := map[string]string{}
		for _, d := range audio.OutputDevices(cx) {
			out[d.ID] = d.Name
		}
		return out
	}
	// deviceRow reads the device list in its own scope, so a device change
	// rebuilds only this row and not the page with the running mic test.
	deviceRow := func(title func() string, testID string, devices func(*core.Scope) map[string]string, current func() string, set func(string)) core.Node {
		return core.Dynamic(func(cx *core.Scope) core.Node {
			names := devices(cx)
			items := []core.Node{a.adwContextMenuRadioItemFunc(nil, func() string { return locales.CallSystemDefault(cx) },
				func() bool { return current() == "" }, func() { set("") })}
			ids := make([]string, 0, len(names))
			for id := range names {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				name := names[id]
				items = append(items, a.adwContextMenuRadioItemFunc(nil, func() string { return name },
					func() bool { return current() == id }, func() { set(id) }))
			}
			return a.adwComboRowFunc(cx, title, func() string { return deviceName(current(), names) }, nil, testID, items...)
		})
	}
	// choosableRow is a device row where the platform lists devices to pick,
	// or a saved pick remains to clear; nil elsewhere.
	choosableRow := func(title func() string, testID string, devices func(*core.Scope) map[string]string, current func() string, set func(string)) core.Node {
		if len(core.Untracked(cx, func() map[string]string { return devices(cx) })) == 0 && core.Untracked(cx, current) == "" {
			return nil
		}
		return deviceRow(title, testID, devices, current, set)
	}
	cameras := core.NewSignalFunc(cx, map[string]string{}, maps.Equal[map[string]string, map[string]string])
	camera.Devices(cx, func(devices []camera.Device, err error) {
		if err != nil {
			return
		}
		names := make(map[string]string, len(devices))
		for _, d := range devices {
			names[string(d.ID)] = d.Name
		}
		cameras.Set(names)
	})
	inputModes := []adwToggleOption{
		{LabelFunc: func() string { return locales.SettingsVoiceActivity(cx) }, Active: func() bool { return !prefs().PushToTalk }, OnPress: func() { s.setPushToTalk(false) }},
		{LabelFunc: func() string { return locales.SettingsVoicePushToTalk(cx) }, Active: func() bool { return prefs().PushToTalk }, OnPress: func() { s.setPushToTalk(true) }},
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: uiPt(20), Top: uiPt(4), Right: uiPt(20), Bottom: uiPt(20)}, Gap: uiPt(18)},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceDevices(cx) }, nil,
				choosableRow(func() string { return locales.CallMicrophone(cx) }, "voice-input", inputs,
					func() string { return prefs().InputDevice }, func(id string) {
						update(func(p *config.CallPrefs) { p.InputDevice = id })
					}),
				choosableRow(func() string { return locales.CallSpeaker(cx) }, "voice-output", outputs,
					func() string { return prefs().OutputDevice }, func(id string) {
						update(func(p *config.CallPrefs) { p.OutputDevice = id })
					}),
				s.micRecordingTestRow(cx),
			),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceProcessing(cx) }, nil,
				a.lockableSwitch(cx, "calls.echo_cancellation", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceEcho(cx) }, nil,
					func() bool { return !prefs().NoEchoCancellation }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoEchoCancellation = !on }) }), func() string { return locales.SettingsVoiceEcho(cx) }),
				a.lockableSwitch(cx, "calls.noise_suppression", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceNoise(cx) }, nil,
					func() bool { return !prefs().NoNoiseSuppression }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoNoiseSuppression = !on }) }), func() string { return locales.SettingsVoiceNoise(cx) }),
				a.lockableSwitch(cx, "calls.auto_gain", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceGain(cx) }, nil,
					func() bool { return !prefs().NoAutoGain }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoAutoGain = !on }) }), func() string { return locales.SettingsVoiceGain(cx) }),
				a.lockableSwitch(cx, "calls.peer_levelling", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoicePeerLevel(cx) }, nil,
					func() bool { return !prefs().NoPeerLevelling }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoPeerLevelling = !on }) }), func() string { return locales.SettingsVoicePeerLevel(cx) }),
			),
			core.Show{
				When: func() bool { return hardwareKeyboard(cx) },
				Then: func(cx *core.Scope) core.Node {
					return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceInputMode(cx) }, nil,
						core.View{
							Children: []core.Node{
								a.lockable(cx, "calls.push_to_talk", nil, activeToggleLabel(inputModes),
									core.View{
										Style:    core.Style{Padding: edgesXY(uiPt(14), uiPt(12))},
										Children: []core.Node{a.adwToggleGroup(cx, inputModes...)},
									},
								),
								core.Show{
									When: func() bool { return prefs().PushToTalk },
									Then: func(cx *core.Scope) core.Node {
										return core.Group{
											a.adwHairline(),
											a.lockable(cx, "calls.push_to_talk_key", func() string { return locales.SettingsVoicePTTKey(cx) },
												func() string { return a.pushToTalkKey() }, s.pushToTalkKeyRow(cx)),
										}
									},
								},
							},
						},
					)
				},
			},
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsCamera(cx) }, nil,
				deviceRow(func() string { return locales.SettingsCameraDevice(cx) }, "camera-device",
					func(*core.Scope) map[string]string { return cameras.Get() },
					func() string { return prefs().CameraDevice }, func(id string) {
						a.applyCallCamera(cx, func(p *config.CallPrefs) { p.CameraDevice = id })
					}),
				s.videoSetting(cx, "calls.camera_height", locales.SettingsResolution, "p", func(p *config.CallPrefs) *int { return &p.CameraHeight }),
				s.videoSetting(cx, "calls.camera_fps", locales.SettingsFrameRate, " FPS", func(p *config.CallPrefs) *int { return &p.CameraFPS }),
				s.cameraPreview(cx)),
			core.Show{
				When: func() bool { return screencapture.Supported(cx) },
				Then: func(cx *core.Scope) core.Node {
					return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsScreenSharing(cx) }, nil,
						s.videoSetting(cx, "calls.screen_height", locales.SettingsResolution, "p", func(p *config.CallPrefs) *int { return &p.ScreenHeight }),
						s.videoSetting(cx, "calls.screen_fps", locales.SettingsFrameRate, " FPS", func(p *config.CallPrefs) *int { return &p.ScreenFPS }),
						core.Show{
							When: func() bool { return screenAudioSettingShown(cx) },
							Then: func(cx *core.Scope) core.Node {
								return a.lockableSwitch(cx, "calls.screen_audio", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsScreenAudio(cx) }, nil,
									func() bool { return prefs().ScreenAudio }, nil,
									func(on bool) { update(func(p *config.CallPrefs) { p.ScreenAudio = on }) }), func() string { return locales.SettingsScreenAudio(cx) })
							},
						},
					)
				},
			},
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabNotifications(cx) }, nil,
				a.lockableSwitch(cx, "calls.ringtone", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceRingtone(cx) }, nil,
					func() bool { return !prefs().SilentRingtone }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.SilentRingtone = !on }) }), func() string { return locales.SettingsVoiceRingtone(cx) }),
				a.lockableSwitch(cx, "calls.cues", a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceCues(cx) }, nil,
					func() bool { return !prefs().SilentCallCues }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.SilentCallCues = !on }) }), func() string { return locales.SettingsVoiceCues(cx) }),
			),
		},
	}
}

// screenAudioSettingShown reports whether the voice tab shows the screen
// audio switch, which sits in the screen sharing group.
func screenAudioSettingShown(cx *core.Scope) bool {
	return screencapture.Supported(cx) && screencapture.AudioSupported(cx)
}

func (s *settingsState) setPushToTalk(on bool) {
	s.app.setCallPrefs(func(p *config.CallPrefs) { p.PushToTalk = on })
}

// pushToTalkKeyRow shows the push to talk key and records a new one.
func (s *settingsState) pushToTalkKeyRow(cx *core.Scope) core.Node {
	a := s.app
	recording := core.NewSignal(cx, false)
	cx.Effect(func() {
		if !recording.Get() {
			return
		}
		for _, k := range core.KeysDown(cx) {
			if k == "escape" {
				recording.Set(false)
				return
			}
			if !slices.Contains(modifierKeys, k) {
				a.setCallPrefs(func(p *config.CallPrefs) { p.PushToTalkKey = k })
				recording.Set(false)
				return
			}
		}
	})
	return a.adwActionRowFunc(cx, func() string { return locales.SettingsVoicePTTKey(cx) }, nil,
		a.adwCompactButton(cx, func() string {
			if recording.Get() {
				return locales.SettingsVoicePTTKeyPress(cx)
			}
			return keyLabel(a.pushToTalkKey())
		}, adwButtonRegular, func() { recording.Set(!recording.Get()) }), nil)
}
