// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crychic/internal/mediacodec/pcm"
)

// tone is n samples of a 440 Hz tone whose loudness follows gain.
func tone(n int, gain func(i int) float64) []int16 {
	out := make([]int16, n)
	for i := range out {
		out[i] = int16(gain(i) * 20000 * math.Sin(2*math.Pi*440*float64(i)/48000))
	}
	return out
}

func encode(t *testing.T, audio []int16, chunk int) (string, Result) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "voice.ogg")
	enc, err := NewEncoder(path)
	if err != nil {
		t.Fatal(err)
	}
	for len(audio) > 0 {
		n := min(chunk, len(audio))
		if err := enc.Write(audio[:n]); err != nil {
			t.Fatal(err)
		}
		audio = audio[n:]
	}
	res, err := enc.Close()
	if err != nil {
		t.Fatal(err)
	}
	return path, res
}

func TestRoundTripKeepsDurationAndShape(t *testing.T) {
	// 2.51 s: a partial last frame, quiet first half, loud second half.
	const n = 48000*2 + 24480
	audio := tone(n, func(i int) float64 {
		if i < n/2 {
			return 0.1
		}
		return 1
	})
	path, res := encode(t, audio, 441)
	if want := time.Duration(n) * time.Second / 48000; res.Duration != want {
		t.Fatalf("encoded duration %v, want %v", res.Duration, want)
	}
	if len(res.Waveform) != 30 {
		t.Fatalf("waveform points %d, want 30", len(res.Waveform))
	}
	if res.Waveform[2] > 200 || res.Waveform[27] < 900 {
		t.Fatalf("waveform lost the shape: %v", res.Waveform)
	}

	mres, err := MeasureFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if diff := mres.Duration - res.Duration; diff < -time.Millisecond || diff > time.Millisecond {
		t.Fatalf("measured duration %v, encoded %v", mres.Duration, res.Duration)
	}
	if len(mres.Waveform) != 30 {
		t.Fatalf("measured waveform points %d, want 30", len(mres.Waveform))
	}
	if mres.Waveform[2] > 200 || mres.Waveform[27] < 900 {
		t.Fatalf("measured waveform lost the shape: %v", mres.Waveform)
	}

	// MeasureFile reads WAV as well.
	var wav bytes.Buffer
	wav.Write(pcm.WAVHeader(48000, len(audio)))
	for _, s := range audio {
		wav.Write(binary.LittleEndian.AppendUint16(nil, uint16(s)))
	}
	wavPath := filepath.Join(t.TempDir(), "tone.wav")
	if err := os.WriteFile(wavPath, wav.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	wres, err := MeasureFile(wavPath)
	if err != nil {
		t.Fatal(err)
	}
	if diff := wres.Duration - res.Duration; diff < -time.Millisecond || diff > time.Millisecond {
		t.Fatalf("WAV measured duration %v, want %v", wres.Duration, res.Duration)
	}
	if wres.Waveform[2] > 200 || wres.Waveform[27] < 900 {
		t.Fatalf("WAV waveform lost the shape: %v", wres.Waveform)
	}
}

func TestEncoderCapsAtMaxDuration(t *testing.T) {
	enc, err := NewEncoder(filepath.Join(t.TempDir(), "voice.ogg"))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Abort()
	enc.limit = 48000
	second := make([]int16, 48000)
	for range 3 {
		if err := enc.Write(second); err != nil {
			t.Fatal(err)
		}
	}
	if d := enc.Duration(); d != time.Second {
		t.Fatalf("duration %v, want 1s", d)
	}
}

func TestEncoderEmptyLeavesNoFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "voice.ogg")
	enc, err := NewEncoder(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Close(); !errors.Is(err, ErrEmpty) {
		t.Fatalf("Close = %v, want ErrEmpty", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an empty recording left a file: %v", err)
	}
}

func TestMeasureRejectsTruncatedAndInvalid(t *testing.T) {
	path, _ := encode(t, tone(48000, func(int) float64 { return 1 }), 960)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cut := filepath.Join(dir, "cut.ogg")
	zeros := filepath.Join(dir, "zeros.wav")
	if err := os.WriteFile(cut, data[:20], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zeros, make([]byte, pcm.WAVHeaderSize), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cut, zeros} {
		if _, err := MeasureFile(p); err == nil {
			t.Errorf("MeasureFile accepted %s", filepath.Base(p))
		}
	}
}

func TestWaveform(t *testing.T) {
	if got := Waveform([]float32{0, 0.5, 1, 0.25}, 2); got[0] != 256 || got[1] != 640 {
		t.Fatalf("Waveform = %v", got)
	}
	if got := Waveform([]float32{0, 0}, 3); len(got) != 3 || got[0] != 0 {
		t.Fatalf("silent Waveform = %v", got)
	}
	if got := NormalizeWaveform([]int{0, 128, 256}); got[1] != 0.5 || got[2] != 1 {
		t.Fatalf("NormalizeWaveform = %v", got)
	}
}

func TestSanitizePCM(t *testing.T) {
	samples := []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 2.5, -3.0, 0.25, -0.5}
	SanitizePCM(samples)
	want := []float32{0, 0, 0, 1, -1, 0.25, -0.5}
	for i := range want {
		if samples[i] != want[i] {
			t.Fatalf("samples[%d] = %v, want %v", i, samples[i], want[i])
		}
	}
}

func TestDecodePCM16kStream(t *testing.T) {
	const n = 48000*2 + 24000 // 2.5 s at 48 kHz
	path, _ := encode(t, tone(n, func(int) float64 { return 0.5 }), 960)

	var total, chunks int
	err := DecodePCM16kStream(t.Context(), path, 10*time.Second, func(chunk []float32) error {
		chunks++
		if len(chunk) == 0 || len(chunk) > transcriptionChunkSamples {
			t.Fatalf("unexpected chunk size %d", len(chunk))
		}
		for _, v := range chunk {
			if v < -1 || v > 1 || math.IsNaN(float64(v)) {
				t.Fatalf("unsanitized sample %v", v)
			}
		}
		total += len(chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("DecodePCM16kStream: %v", err)
	}
	if chunks < 3 {
		t.Fatalf("chunks = %d, want >= 3 for 2.5 s audio", chunks)
	}
	wantSamples := 16000*2 + 8000
	if diff := total - wantSamples; diff < -1600 || diff > 1600 {
		t.Fatalf("decoded %d samples at 16 kHz, want ~%d", total, wantSamples)
	}

	if err := DecodePCM16kStream(t.Context(), path, time.Second, func([]float32) error { return nil }); !errors.Is(err, ErrTooLong) {
		t.Fatalf("short maxDuration = %v, want ErrTooLong", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := DecodePCM16kStream(ctx, path, 10*time.Second, func([]float32) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context = %v, want context.Canceled", err)
	}
}

func TestDecimator48To16PassbandStopbandAndChunkInvariance(t *testing.T) {
	t.Parallel()
	const n = 4800 // 100 ms at 48 kHz -> 1600 samples at 16 kHz

	// 1. Passband (1 kHz) preserves signal energy; stopband (14 kHz) is attenuated.
	makeSine := func(freq float64) []int16 {
		out := make([]int16, n)
		for i := range out {
			out[i] = int16(16384 * math.Sin(2*math.Pi*freq*float64(i)/SampleRate))
		}
		return out
	}
	rmsOf := func(s []float32) float64 {
		// Skip first/last 20 output samples to avoid edge transients.
		mid := s[20 : len(s)-20]
		var sum float64
		for _, v := range mid {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(mid)))
	}

	dPass := NewDecimator48To16()
	passOut := dPass.PushInt16(makeSine(1000), nil)
	passOut = dPass.Flush(passOut)
	if len(passOut) != n/decimFactor {
		t.Fatalf("decimated length = %d, want %d", len(passOut), n/decimFactor)
	}
	wantRMS := 0.5 / math.Sqrt2
	if got := rmsOf(passOut); math.Abs(got-wantRMS) > 0.03 {
		t.Fatalf("1 kHz RMS = %.4f, want ~%.4f", got, wantRMS)
	}

	dStop := NewDecimator48To16()
	stopOut := dStop.PushInt16(makeSine(14000), nil)
	stopOut = dStop.Flush(stopOut)
	if got := rmsOf(stopOut); got > 0.02 {
		t.Fatalf("14 kHz RMS = %.4f, want < 0.02 (aliased stopband)", got)
	}

	// 2. Arbitrary chunking yields bit-identical output.
	src := makeSine(880)
	dOne := NewDecimator48To16()
	whole := dOne.Flush(dOne.PushInt16(src, nil))

	dChunked := NewDecimator48To16()
	var chunked []float32
	sizes := []int{1, 2, 3, 7, 13, 47, 128, 333}
	for off, step := 0, 0; off < len(src); step++ {
		k := min(sizes[step%len(sizes)], len(src)-off)
		chunked = dChunked.PushInt16(src[off:off+k], chunked)
		off += k
	}
	chunked = dChunked.Flush(chunked)
	if len(chunked) != len(whole) {
		t.Fatalf("chunked len = %d, whole len = %d", len(chunked), len(whole))
	}
	for i := range whole {
		if chunked[i] != whole[i] {
			t.Fatalf("sample %d mismatch: chunked=%v whole=%v", i, chunked[i], whole[i])
		}
	}
}

