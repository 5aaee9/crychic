// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"math"
	"slices"
	"time"
)

// WaveformMax is the top of an MSC1767 audio waveform's scale.
const WaveformMax = 1024

// levelFrame is the stretch of audio one level covers.
const levelFrame = 20 * time.Millisecond

// waveformPoints is how many points a message of duration d gets: one per
// 125 ms, from 30 to 120.
func waveformPoints(d time.Duration) int {
	return min(max(int(d/(125*time.Millisecond)), 30), 120)
}

// Waveform folds per-frame levels into n points on the 0 to WaveformMax
// scale, the loudest point at the top.
func Waveform(levels []float32, n int) []int {
	if n <= 0 || len(levels) == 0 {
		return nil
	}
	out := make([]int, n)
	peak := slices.Max(levels)
	if peak <= 0 {
		return out
	}
	for i := range out {
		lo := i * len(levels) / n
		hi := max((i+1)*len(levels)/n, lo+1)
		var sum float32
		for _, l := range levels[lo:min(hi, len(levels))] {
			sum += l
		}
		mean := sum / float32(min(hi, len(levels))-lo)
		out[i] = int(math.Round(float64(mean / peak * WaveformMax)))
	}
	return out
}

// rms is the root mean square of samples, from 0 to 1.
func rms(samples []int16) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		v := float64(s) / 32768
		sum += v * v
	}
	return float32(math.Sqrt(sum / float64(len(samples))))
}

// rmsFloat32 is the root mean square of samples.
func rmsFloat32(samples []float32) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		v := float64(s)
		sum += v * v
	}
	return float32(math.Sqrt(sum / float64(len(samples))))
}

// NormalizeWaveform scales a received waveform so its loudest point is 1.
// Senders scale waveforms differently, so only the shape is comparable.
func NormalizeWaveform(points []int) []float32 {
	if len(points) == 0 {
		return nil
	}
	peak := max(slices.Max(points), 1)
	out := make([]float32, len(points))
	for i, p := range points {
		out[i] = min(max(float32(p)/float32(peak), 0), 1)
	}
	return out
}
