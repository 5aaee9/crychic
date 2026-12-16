// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/rs/zerolog/log"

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
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceDevices(cx) }, nil,
				deviceRow(func() string { return locales.CallMicrophone(cx) }, "voice-input", inputs,
					func() string { return prefs().InputDevice }, func(id string) {
						update(func(p *config.CallPrefs) { p.InputDevice = id })
					}),
				deviceRow(func() string { return locales.CallSpeaker(cx) }, "voice-output", outputs,
					func() string { return prefs().OutputDevice }, func(id string) {
						update(func(p *config.CallPrefs) { p.OutputDevice = id })
					}),
				s.micTestRow(cx),
			),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceProcessing(cx) }, nil,
				a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceEcho(cx) }, nil,
					func() bool { return !prefs().NoEchoCancellation }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoEchoCancellation = !on }) }),
				a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceNoise(cx) }, nil,
					func() bool { return !prefs().NoNoiseSuppression }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoNoiseSuppression = !on }) }),
				a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceGain(cx) }, nil,
					func() bool { return !prefs().NoAutoGain }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.NoAutoGain = !on }) }),
			),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsVoiceInputMode(cx) }, nil,
				a.adwInlineToggleRow(cx, func() string { return locales.SettingsVoiceInputMode(cx) }, []adwToggleOption{
					{LabelFunc: func() string { return locales.SettingsVoiceActivity(cx) }, Active: func() bool { return !prefs().PushToTalk }, OnPress: func() { s.setPushToTalk(false) }},
					{LabelFunc: func() string { return locales.SettingsVoicePushToTalk(cx) }, Active: func() bool { return prefs().PushToTalk }, OnPress: func() { s.setPushToTalk(true) }},
				}),
				core.Show{
					When: func() bool { return prefs().PushToTalk },
					Then: s.pushToTalkKeyRow,
				},
			),
			a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsTabNotifications(cx) }, nil,
				a.adwSwitchRowFunc(cx, func() string { return locales.SettingsVoiceRingtone(cx) }, nil,
					func() bool { return !prefs().SilentRingtone }, nil,
					func(on bool) { update(func(p *config.CallPrefs) { p.SilentRingtone = !on }) }),
			),
		},
	}
}

func (s *settingsState) setPushToTalk(on bool) {
	s.app.setCallPrefs(func(p *config.CallPrefs) { p.PushToTalk = on })
	if s.app.activeCall.Get().Active() {
		go s.app.calls.SetPushToTalk(on)
	}
}

// micTestRow opens the mic while the user tests it, and shows the input level.
func (s *settingsState) micTestRow(cx *core.Scope) core.Node {
	a := s.app
	testing := core.NewSignal(cx, false)
	level := core.NewSignal[float32](cx, 0)
	var sess *voice.Session
	stop := func() {
		if sess != nil {
			sess.Close()
			sess = nil
		}
		testing.Set(false)
		level.Set(0)
	}
	cx.Cleanup(stop)
	start := func() {
		p := a.audioPrefs()
		var peak atomic.Uint32
		var frames int
		ss, err := voice.Open(cx, voice.Config{
			InputDevice:             p.InputDevice,
			OutputDevice:            p.OutputDevice,
			DisableEchoCancellation: p.DisableEchoCancellation,
			DisableNoiseSuppression: p.DisableNoiseSuppression,
			DisableAutoGainControl:  p.DisableAutoGainControl,
			OnCapture: func(samples []float32) {
				var sum float64
				for _, v := range samples {
					sum += float64(v * v)
				}
				if len(samples) > 0 {
					peak.Store(math.Float32bits(float32(math.Sqrt(sum / float64(len(samples))))))
				}
				frames++
				if frames%4 == 0 {
					v := math.Float32frombits(peak.Load())
					cx.Post(func() { level.Set(v) })
				}
			},
		})
		if err != nil {
			log.Warn().Err(err).Msg("Failed to open microphone test")
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		if err := ss.Start(); err != nil {
			log.Warn().Err(err).Msg("Failed to start microphone test")
			ss.Close()
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		sess = ss
		testing.Set(true)
	}
	meter := core.View{
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(micMeterWidth), Height: core.Pt(6), CornerRadius: 3, Background: a.roles().Fill, Overflow: core.Hidden}
		},
		Children: []core.Node{core.View{StyleFunc: func() core.Style {
			// Speech sits around -30 dBFS; scale so it fills about half.
			fill := min(1, float64(level.Get())*8)
			return core.Style{Width: core.Pt(micMeterWidth * core.Points(fill)), Height: core.Pct(100), Background: a.roles().TextSecondary}
		}}},
	}
	return a.adwActionRowFunc(cx, func() string { return locales.SettingsVoiceMicTest(cx) }, nil,
		core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
			Children: []core.Node{
				core.Show{When: testing.Get, Then: func(*core.Scope) core.Node { return meter }},
				a.adwCompactButton(cx, func() string {
					if testing.Get() {
						return locales.SettingsVoiceMicTestStop(cx)
					}
					return locales.SettingsVoiceMicTest(cx)
				}, adwButtonRegular, func() {
					if testing.Get() {
						stop()
					} else {
						start()
					}
				}),
			},
		}, nil)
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
