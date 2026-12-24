// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/binary"
	"math"
	"os"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/rs/zerolog/log"

	"crychic/internal/locales"
	"crychic/internal/mediacodec/pcm"
)

// voiceRecordingTest records the processed microphone signal for local playback.
// The file is temporary and belongs to the settings page scope.
type voiceRecordingTest struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	dataSize int64
	player   *audioPlayer
}

func (s *settingsState) micRecordingTestRow(cx *core.Scope) core.Node {
	a := s.app
	testing := core.NewSignal(cx, false)
	recorded := core.NewSignal(cx, false)
	playing := core.NewSignal(cx, false)
	level := core.NewSignal[float32](cx, 0)
	var session *voice.Session
	var test voiceRecordingTest

	remove := func() {
		test.mu.Lock()
		if test.player != nil {
			test.player.Close()
			test.player = nil
		}
		path := test.path
		test.path = ""
		test.file = nil
		test.dataSize = 0
		test.mu.Unlock()
		playing.Set(false)
		recorded.Set(false)
		if path != "" {
			_ = os.Remove(path)
		}
	}
	stop := func() {
		if session != nil {
			session.Close()
			session = nil
		}
		testing.Set(false)
		level.Set(0)
		test.mu.Lock()
		file := test.file
		dataSize := test.dataSize
		test.file = nil
		test.mu.Unlock()
		if file == nil {
			return
		}
		if err := finishWAV(file, dataSize); err != nil {
			_ = os.Remove(file.Name())
			recorded.Set(false)
			return
		}
		recorded.Set(dataSize > 0)
	}
	cx.Cleanup(func() { stop(); remove() })

	start := func() {
		stop()
		remove()
		f, err := os.CreateTemp("", "crychic-mic-test-*.wav")
		if err != nil {
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		if err := writeWAVHeader(f, 0); err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		test.mu.Lock()
		test.file, test.path, test.dataSize = f, f.Name(), 0
		test.mu.Unlock()
		p := a.audioPrefs()
		var peak atomic.Uint32
		var frames atomic.Int64
		ss, err := voice.Open(cx, voice.Config{
			InputDevice:             p.InputDevice,
			OutputDevice:            p.OutputDevice,
			DisableEchoCancellation: p.DisableEchoCancellation,
			DisableNoiseSuppression: p.DisableNoiseSuppression,
			DisableAutoGainControl:  p.DisableAutoGainControl,
			OnCapture: func(samples []float32) {
				test.mu.Lock()
				if test.file != nil {
					for _, sample := range samples {
						var b [2]byte
						binary.LittleEndian.PutUint16(b[:], uint16(pcm.Int16(sample)))
						if _, err := test.file.Write(b[:]); err == nil {
							test.dataSize += 2
						}
					}
				}
				test.mu.Unlock()
				var sum float64
				for _, sample := range samples {
					sum += float64(sample * sample)
				}
				if len(samples) > 0 {
					peak.Store(math.Float32bits(float32(math.Sqrt(sum / float64(len(samples))))))
				}
				if frames.Add(1)%4 == 0 {
					v := math.Float32frombits(peak.Load())
					cx.Post(func() { level.Set(v) })
				}
			},
		})
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			test.mu.Lock()
			test.file, test.path = nil, ""
			test.mu.Unlock()
			log.Warn().Err(err).Msg("Failed to open microphone recording test")
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		if err := ss.Start(); err != nil {
			ss.Close()
			_ = f.Close()
			_ = os.Remove(f.Name())
			test.mu.Lock()
			test.file, test.path = nil, ""
			test.mu.Unlock()
			log.Warn().Err(err).Msg("Failed to start microphone recording test")
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		session = ss
		testing.Set(true)
	}
	play := func() {
		test.mu.Lock()
		if test.player != nil {
			p := test.player
			test.player = nil
			test.mu.Unlock()
			p.Close()
			playing.Set(false)
			return
		}
		path := test.path
		test.mu.Unlock()
		if path == "" {
			return
		}
		var ap *audioPlayer
		stopPlayer := func() {
			test.mu.Lock()
			match := test.player == ap
			if match {
				test.player = nil
			}
			test.mu.Unlock()
			if match {
				ap.Close()
				playing.Set(false)
			}
		}
		var device string
		if a.callPrefs != nil {
			device = a.audioPrefs().OutputDevice
		}
		ap, err := openAudioPlayer(cx, path, audioPlayerOptions{
			Device:     device,
			OpenOutput: a.audioOutputFn,
			OnState: func(st playbackState) {
				if st.Err != nil {
					log.Warn().Err(st.Err).Msg("Failed to play microphone recording")
					stopPlayer()
					a.showToast(locales.CallFailedAudio(cx))
					return
				}
				if st.Ended {
					stopPlayer()
				}
			},
			OnInterrupt: func(error) {
				stopPlayer()
			},
		})
		if err != nil {
			log.Warn().Err(err).Msg("Failed to open microphone recording playback")
			playing.Set(false)
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		test.mu.Lock()
		test.player = ap
		test.mu.Unlock()
		if err := ap.Play(); err != nil {
			log.Warn().Err(err).Msg("Failed to start microphone recording playback")
			stopPlayer()
			a.showToast(locales.CallFailedAudio(cx))
			return
		}
		playing.Set(true)
	}

	meter := core.View{
		StyleFunc: func() core.Style {
			return core.Style{Width: core.Pt(uiPt(micMeterWidth)), Height: core.Pt(uiPt(6)), CornerRadius: uiPt(3), Background: a.roles().Fill, Overflow: core.Hidden}
		},
		Children: []core.Node{core.View{StyleFunc: func() core.Style {
			fill := min(1, float64(level.Get())*8)
			return core.Style{Width: core.Pt(uiPt(micMeterWidth) * core.Points(fill)), Height: core.Pct(100), Background: a.roles().TextSecondary}
		}}},
	}
	return a.adwActionRowFunc(cx, func() string { return locales.SettingsVoiceMicTest(cx) }, nil,
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(12)}, Children: []core.Node{
			core.Show{When: testing.Get, Then: func(*core.Scope) core.Node { return meter }},
			core.Show{When: func() bool { return recorded.Get() && !testing.Get() }, Then: func(*core.Scope) core.Node {
				return a.adwCompactButton(cx, func() string {
					if playing.Get() {
						return locales.MsgVoicePause(cx)
					}
					return locales.MsgVoicePlay(cx)
				}, adwButtonRegular, play)
			}},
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
		}}, nil)
}

func writeWAVHeader(f *os.File, dataSize int64) error {
	_, err := f.WriteAt(pcm.WAVHeader(48000, int(dataSize/2)), 0)
	return err
}

func finishWAV(f *os.File, dataSize int64) error {
	if err := writeWAVHeader(f, dataSize); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
