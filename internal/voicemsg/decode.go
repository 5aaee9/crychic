// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
)

// maxPlayback bounds what MeasureFile measures: a voice message runs
// MaxDuration at most.
const maxPlayback = 2 * MaxDuration

// measureRate is the rate MeasureFile decodes at: a level is the loudness
// of 20 ms, which needs no more.
const measureRate = 8000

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
