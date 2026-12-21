// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pcm

// Resampler converts mono audio between sample rates by linear interpolation.
type Resampler struct {
	step float64
	pos  float64
	prev float32
}

// NewResampler returns a Resampler from rate from to rate to, in Hz.
func NewResampler(from, to int) *Resampler {
	return &Resampler{step: float64(from) / float64(to)}
}

// Process appends in, resampled, to out.
func (r *Resampler) Process(in []float32, out []float32) []float32 {
	for len(in) > 0 {
		for r.pos < 1 {
			out = append(out, r.prev+float32(r.pos)*(in[0]-r.prev))
			r.pos += r.step
		}
		r.pos--
		r.prev = in[0]
		in = in[1:]
	}
	return out
}

// Downmix averages interleaved frames of channels into mono.
func Downmix(in []float32, channels int, out []float32) []float32 {
	if channels == 1 {
		return append(out, in...)
	}
	for i := 0; i+channels <= len(in); i += channels {
		var sum float32
		for c := range channels {
			sum += in[i+c]
		}
		out = append(out, sum/float32(channels))
	}
	return out
}
