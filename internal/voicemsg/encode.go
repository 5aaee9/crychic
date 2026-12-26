// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package voicemsg records voice messages to Ogg Opus and decodes them for
// playback, with the waveform MSC1767 audio events carry.
package voicemsg

import (
	"errors"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
)

// MaxDuration is the longest voice message a recording makes.
const MaxDuration = 15 * time.Minute

// SampleRate is the rate of the mono samples Encoder takes.
const SampleRate = 48000

// voiceBitrate keeps speech clear at 3 kB a second.
const voiceBitrate = 24_000

// levelSamples is how many samples one level covers.
const levelSamples = SampleRate * int(levelFrame) / int(time.Second)

// ErrEmpty is a recording that ended before any audio arrived.
var ErrEmpty = errors.New("voicemsg: nothing was recorded")

// Result is what a finished recording sends along with its file.
type Result struct {
	Duration time.Duration
	// Waveform has 30 to 120 points from 0 to WaveformMax.
	Waveform []int
}

// Encoder writes 48 kHz mono 16-bit PCM as an Ogg Opus file. Write and
// Close may run on different goroutines.
type Encoder struct {
	mu  sync.Mutex
	aw  *mediafile.AudioWriter
	buf []float32
	// level is the samples of the level being measured.
	level []int16

	samples int
	// limit is MaxDuration in samples.
	limit  int
	levels []float32
	closed bool
	err    error
}

// NewEncoder starts an Ogg Opus file at path, which appears there once
// Close finishes it.
func NewEncoder(path string) (*Encoder, error) {
	aw, err := mediafile.CreateAudio(path, mediafile.AudioConfig{
		Container:  mediafile.Ogg,
		SampleRate: SampleRate,
		Channels:   1,
		Bitrate:    voiceBitrate,
	})
	if err != nil {
		return nil, err
	}
	return &Encoder{aw: aw, limit: int(MaxDuration/time.Second) * SampleRate}, nil
}

// Write encodes pcm, 48 kHz mono samples. Samples past MaxDuration are
// dropped.
func (e *Encoder) Write(pcm []int16) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.err != nil || e.closed {
		return e.err
	}
	pcm = pcm[:min(len(pcm), max(e.limit-e.samples, 0))]
	if len(pcm) == 0 {
		return nil
	}
	e.samples += len(pcm)
	e.buf = e.buf[:0]
	for _, s := range pcm {
		e.buf = append(e.buf, float32(s)/32768)
	}
	for rest := pcm; len(rest) > 0; {
		n := min(levelSamples-len(e.level), len(rest))
		e.level = append(e.level, rest[:n]...)
		rest = rest[n:]
		if len(e.level) == levelSamples {
			e.levels = append(e.levels, rms(e.level))
			e.level = e.level[:0]
		}
	}
	e.err = e.aw.WriteAudio(e.buf)
	return e.err
}

// Duration is how much audio Write took so far.
func (e *Encoder) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return samplesDuration(e.samples)
}

// Levels appends to dst the loudness, from 0 to 1, of the last n 20 ms
// frames, oldest first.
func (e *Encoder) Levels(dst []float32, n int) []float32 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append(dst, e.levels[max(len(e.levels)-n, 0):]...)
}

// Close encodes the rest of the audio, finishes the file and reports what
// was recorded. A failed or empty recording leaves no file.
func (e *Encoder) Close() (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Result{}, errors.New("voicemsg: encoder closed")
	}
	e.closed = true
	if e.err != nil || e.samples == 0 {
		_ = e.aw.Abort()
		if e.err != nil {
			return Result{}, e.err
		}
		return Result{}, ErrEmpty
	}
	if len(e.level) > 0 {
		e.levels = append(e.levels, rms(e.level))
	}
	if err := e.aw.Close(); err != nil {
		return Result{}, err
	}
	d := samplesDuration(e.samples)
	return Result{Duration: d, Waveform: Waveform(e.levels, waveformPoints(d))}, nil
}

// Abort stops the recording without finishing its file, leaving none.
func (e *Encoder) Abort() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.closed {
		e.closed = true
		_ = e.aw.Abort()
	}
}

func samplesDuration(n int) time.Duration {
	return time.Duration(n) * time.Second / SampleRate
}
