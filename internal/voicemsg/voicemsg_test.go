// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package voicemsg

import (
	"bytes"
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
