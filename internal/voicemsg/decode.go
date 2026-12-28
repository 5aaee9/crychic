// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
)

// maxPlayback bounds what MeasureFile measures: a voice message runs
// MaxDuration at most.
const maxPlayback = 2 * MaxDuration

// measureRate is the rate MeasureFile decodes at: a level is the loudness
// of 20 ms, which needs no more.
const measureRate = 8000

// TranscriptionSampleRate is the 16 kHz mono PCM rate expected by speech
// recognition engines.
const TranscriptionSampleRate = 16000

// transcriptionChunkSamples delivers 1 second of 16 kHz mono audio per step.
const transcriptionChunkSamples = TranscriptionSampleRate

// ErrTooLong is an audio stream longer than any voice message.
var ErrTooLong = errors.New("voicemsg: audio is too long to be a voice message")

// MeasureFile decodes the audio file at path in memory and measures its
// duration and MSC1767 waveform.
func MeasureFile(path string) (Result, error) {
	mono, err := mediafile.DecodeAudio(path, measureRate, 1)
	if err != nil {
		return Result{}, err
	}
	if len(mono) == 0 {
		return Result{}, ErrEmpty
	}
	d := time.Duration(len(mono)) * time.Second / measureRate
	if d > maxPlayback {
		return Result{}, ErrTooLong
	}
	per := measureRate * int(levelFrame) / int(time.Second)
	levels := make([]float32, 0, len(mono)/per+1)
	for len(mono) > 0 {
		n := min(per, len(mono))
		levels = append(levels, rmsFloat32(mono[:n]))
		mono = mono[n:]
	}
	return Result{Duration: d, Waveform: Waveform(levels, waveformPoints(d))}, nil
}

// DecodePCM16kStream decodes the audio file at path to 16 kHz mono float32
// samples in [-1, 1] and passes bounded chunks to consume. A zero maxDuration
// defaults to maxPlayback.
func DecodePCM16kStream(ctx context.Context, path string, maxDuration time.Duration, consume func([]float32) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxDuration <= 0 {
		maxDuration = maxPlayback
	}
	mono, err := mediafile.DecodeAudio(path, TranscriptionSampleRate, 1)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(mono) == 0 {
		return ErrEmpty
	}
	d := time.Duration(len(mono)) * time.Second / TranscriptionSampleRate
	if d > maxDuration {
		return ErrTooLong
	}
	SanitizePCM(mono)
	for len(mono) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(transcriptionChunkSamples, len(mono))
		if err := consume(mono[:n]); err != nil {
			return err
		}
		mono = mono[n:]
	}
	return nil
}

// SanitizePCM replaces non-finite samples with zero and clamps values to [-1, 1].
func SanitizePCM(samples []float32) {
	for i, v := range samples {
		f := float64(v)
		switch {
		case math.IsNaN(f) || math.IsInf(f, 0):
			samples[i] = 0
		case v > 1:
			samples[i] = 1
		case v < -1:
			samples[i] = -1
		}
	}
}
