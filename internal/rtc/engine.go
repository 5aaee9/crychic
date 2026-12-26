// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"crychic/internal/mediacodec/opus"
	"crychic/internal/mediacodec/pcm"
)

// sendQueue holds encoded frames between the capture thread and the sender.
const sendQueue = 25

// engine encodes captured audio and mixes the remote streams for playback.
type engine struct {
	rate, channels int

	enc    *opus.Encoder
	capIn  []float32
	capBuf []float32
	capRes *pcm.Resampler
	out    chan []byte

	streams atomic.Pointer[[]*remoteStream]
	mu      sync.Mutex

	mixFrame []float32
	renOut   []float32
	renRes   *pcm.Resampler

	localLevel atomic.Uint32
	cue        atomic.Pointer[cuePlayer]
}

func newEngine(rate, channels int, out chan []byte) (*engine, error) {
	enc, err := opus.NewEncoder()
	if err != nil {
		return nil, err
	}
	e := &engine{
		rate:     rate,
		channels: max(channels, 1),
		enc:      enc,
		out:      out,
		mixFrame: make([]float32, opus.FrameSize),
	}
	if rate != opus.SampleRate {
		e.capRes = pcm.NewResampler(rate, opus.SampleRate)
		e.renRes = pcm.NewResampler(opus.SampleRate, rate)
	}
	e.streams.Store(&[]*remoteStream{})
	return e, nil
}

func (e *engine) onCapture(samples []float32) {
	e.capBuf = pcm.Downmix(samples, e.channels, e.capBuf[:0])
	if e.capRes != nil {
		e.capIn = e.capRes.Process(e.capBuf, e.capIn)
	} else {
		e.capIn = append(e.capIn, e.capBuf...)
	}
	for len(e.capIn) >= opus.FrameSize {
		frame := e.capIn[:opus.FrameSize]
		e.localLevel.Store(math.Float32bits(rms(frame)))
		if packet, err := opus.Encode(e.enc, frame); err == nil && len(packet) > 0 {
			select {
			case e.out <- packet:
			default:
			}
		}
		e.capIn = append(e.capIn[:0], e.capIn[opus.FrameSize:]...)
	}
}

func (e *engine) onRender(buf []float32) int {
	frames := len(buf) / e.channels
	for len(e.renOut) < frames {
		clear(e.mixFrame)
		for _, s := range *e.streams.Load() {
			s.next(e.mixFrame)
		}
		if p := e.cue.Load(); p != nil && p.mix(e.mixFrame) {
			e.cue.CompareAndSwap(p, nil)
		}
		for i, v := range e.mixFrame {
			e.mixFrame[i] = softLimit(v)
		}
		if e.renRes != nil {
			e.renOut = e.renRes.Process(e.mixFrame, e.renOut)
		} else {
			e.renOut = append(e.renOut, e.mixFrame...)
		}
	}
	for i := range frames {
		for c := range e.channels {
			buf[i*e.channels+c] = e.renOut[i]
		}
	}
	e.renOut = append(e.renOut[:0], e.renOut[frames:]...)
	return frames
}

// playCue plays c over the call audio, replacing any cue still playing.
func (e *engine) playCue(c Cue) { e.cue.Store(newCuePlayer(c)) }

func (e *engine) addStream(s *remoteStream) {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(*e.streams.Load()), func(old *remoteStream) bool {
		if old.identity != s.identity {
			return false
		}
		if old != s {
			old.close()
		}
		return true
	})
	next = append(next, s)
	e.streams.Store(&next)
}

func (e *engine) removeStream(match func(*remoteStream) bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(*e.streams.Load()), func(s *remoteStream) bool {
		if !match(s) {
			return false
		}
		s.close()
		return true
	})
	e.streams.Store(&next)
}

func (e *engine) LocalLevel() float32 { return math.Float32frombits(e.localLevel.Load()) }

func (e *engine) streamSnapshots() []remoteStreamStats {
	streams := *e.streams.Load()
	snapshots := make([]remoteStreamStats, len(streams))
	for i, s := range streams {
		snapshots[i] = s.statsSnapshot()
	}
	return snapshots
}

func (e *engine) levels() map[string]float32 {
	out := map[string]float32{}
	for _, s := range *e.streams.Load() {
		if s.screenAudio {
			continue
		}
		out[s.identity] = s.Level()
	}
	return out
}
