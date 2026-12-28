// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import "math"

const (
	decimFactor = SampleRate / TranscriptionSampleRate // 3 (48 kHz -> 16 kHz)
	decimTaps   = 21
	decimCutoff = 6800.0
)

var decimKernel [decimTaps]float32

func init() {
	// 21-tap Blackman-windowed sinc low-pass filter normalized to unity DC gain.
	const half = (decimTaps - 1) / 2
	fc := decimCutoff / float64(SampleRate)
	var coeffs [decimTaps]float64
	var sum float64
	for i := range decimTaps {
		x := float64(i - half)
		var sinc float64
		if x == 0 {
			sinc = 2 * fc
		} else {
			sinc = math.Sin(2*math.Pi*fc*x) / (math.Pi * x)
		}
		w := 0.42 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(decimTaps-1)) +
			0.08*math.Cos(4*math.Pi*float64(i)/float64(decimTaps-1))
		coeffs[i] = sinc * w
		sum += coeffs[i]
	}
	for i, c := range coeffs {
		decimKernel[i] = float32(c / sum)
	}
}

// Decimator48To16 streams 48 kHz mono int16 PCM into anti-aliased 16 kHz mono
// float32 PCM in [-1, 1] for live speech recognition.
type Decimator48To16 struct {
	buf []float32
}

// NewDecimator48To16 returns a stateful 48 kHz to 16 kHz decimator.
func NewDecimator48To16() *Decimator48To16 {
	// Pad half-filter leading zeros so output aligns with the first input sample.
	const pad = (decimTaps - 1) / 2
	return &Decimator48To16{buf: make([]float32, pad, 1024)}
}

// PushInt16 filters and decimates 48 kHz mono int16 samples, appending 16 kHz
// float32 samples in [-1, 1] to dst.
func (d *Decimator48To16) PushInt16(src []int16, dst []float32) []float32 {
	if d == nil || len(src) == 0 {
		return dst
	}
	if len(d.buf) == 0 {
		const pad = (decimTaps - 1) / 2
		d.buf = make([]float32, pad, pad+len(src))
	}
	for _, s := range src {
		v := float32(s) / 32768
		if v < -1 {
			v = -1
		}
		d.buf = append(d.buf, v)
	}
	return d.drain(dst)
}

// Flush drains the remaining filter tail into dst.
func (d *Decimator48To16) Flush(dst []float32) []float32 {
	if d == nil || len(d.buf) == 0 {
		return dst
	}
	const pad = (decimTaps - 1) / 2
	for range pad {
		d.buf = append(d.buf, 0)
	}
	return d.drain(dst)
}

func (d *Decimator48To16) drain(dst []float32) []float32 {
	pos := 0
	for pos+decimTaps <= len(d.buf) {
		var acc float32
		window := d.buf[pos : pos+decimTaps]
		for i, k := range decimKernel {
			acc += window[i] * k
		}
		if acc > 1 {
			acc = 1
		} else if acc < -1 {
			acc = -1
		}
		dst = append(dst, acc)
		pos += decimFactor
	}
	if pos > 0 {
		remaining := copy(d.buf, d.buf[pos:])
		d.buf = d.buf[:remaining]
	}
	return dst
}
