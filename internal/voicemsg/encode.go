// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package voicemsg records voice messages to Ogg Opus and decodes them for
// playback, with the waveform MSC1767 audio events carry.
package voicemsg

import (
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/container/ogg"

	"crychic/internal/mediacodec/opus"
)

// MaxDuration is the longest voice message a recording makes.
const MaxDuration = 15 * time.Minute

// ErrEmpty is a recording that ended before any audio arrived.
var ErrEmpty = errors.New("voicemsg: nothing was recorded")

// Result is what a finished recording sends along with its file.
type Result struct {
	Duration time.Duration
	// Waveform has 30 to 120 points from 0 to WaveformMax.
	Waveform []int
}

// Encoder writes 48 kHz mono 16-bit PCM as an Ogg Opus stream. Write and
// Close may run on different goroutines.
type Encoder struct {
	mu        sync.Mutex
	enc       *gopus.Encoder
	ogg       *ogg.Writer
	lookahead int
	frame     []int16
	packet    []byte
	// held is the last encoded packet, written once the next one shows it
	// was not the final packet.
	held    []byte
	encoded int
	samples int
	// limit is MaxDuration in samples.
	limit  int
	levels []float32
	closed bool
	err    error
}

// NewEncoder starts an Ogg Opus stream on w.
func NewEncoder(w io.Writer) (*Encoder, error) {
	enc, err := opus.NewMessageEncoder()
	if err != nil {
		return nil, err
	}
	lookahead := enc.Lookahead()
	writer, err := ogg.NewWriterWithConfig(w, ogg.WriterConfig{
		SampleRate:    opus.SampleRate,
		Channels:      opus.Channels,
		PreSkip:       uint16(lookahead),
		MappingFamily: ogg.MappingFamilyRTP,
		StreamCount:   1,
	})
	if err != nil {
		return nil, fmt.Errorf("ogg writer: %w", err)
	}
	return &Encoder{
		enc:       enc,
		ogg:       writer,
		lookahead: lookahead,
		frame:     make([]int16, 0, opus.FrameSize),
		packet:    make([]byte, opus.MaxPacket),
		limit:     int(MaxDuration/time.Second) * opus.SampleRate,
	}, nil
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
	e.samples += len(pcm)
	for len(pcm) > 0 {
		n := min(opus.FrameSize-len(e.frame), len(pcm))
		e.frame = append(e.frame, pcm[:n]...)
		pcm = pcm[n:]
		if len(e.frame) == opus.FrameSize {
			e.levels = append(e.levels, rms(e.frame))
			if e.err = e.encodeFrame(); e.err != nil {
				return e.err
			}
		}
	}
	return nil
}

func (e *Encoder) encodeFrame() error {
	if e.held != nil {
		if err := e.ogg.WritePacket(e.held, opus.FrameSize); err != nil {
			return fmt.Errorf("ogg write: %w", err)
		}
	}
	n, err := e.enc.EncodeInt16(e.frame, e.packet)
	if err != nil {
		return fmt.Errorf("opus encode: %w", err)
	}
	e.held = append(e.held[:0], e.packet[:n]...)
	e.encoded += opus.FrameSize
	e.frame = e.frame[:0]
	return nil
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

// Close encodes the rest of the audio, ends the stream and reports what was
// recorded. It does not close the writer.
func (e *Encoder) Close() (Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return Result{}, errors.New("voicemsg: encoder closed")
	}
	e.closed = true
	if e.err != nil {
		return Result{}, e.err
	}
	if e.samples == 0 {
		return Result{}, ErrEmpty
	}
	if len(e.frame) > 0 {
		e.levels = append(e.levels, rms(e.frame))
	}
	// The encoder lags by its lookahead, so silence pushes the last real
	// samples out before the final packet.
	for e.encoded < e.samples+e.lookahead || len(e.frame) > 0 {
		e.frame = append(e.frame, make([]int16, opus.FrameSize-len(e.frame))...)
		if err := e.encodeFrame(); err != nil {
			return Result{}, err
		}
	}
	last := e.samples + e.lookahead - (e.encoded - opus.FrameSize)
	if err := e.ogg.WriteFinalPacket(e.held, last); err != nil {
		return Result{}, fmt.Errorf("ogg write: %w", err)
	}
	d := samplesDuration(e.samples)
	return Result{Duration: d, Waveform: Waveform(e.levels, waveformPoints(d))}, nil
}

func samplesDuration(n int) time.Duration {
	return time.Duration(n) * time.Second / opus.SampleRate
}
