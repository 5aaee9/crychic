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
	"slices"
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

func encode(t *testing.T, audio []int16, chunk int) ([]byte, Result) {
	t.Helper()
	var buf bytes.Buffer
	enc, err := NewEncoder(&buf)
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
	return buf.Bytes(), res
}

func decode(t *testing.T, data []byte) ([]int16, Result) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "out.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res, err := DecodeWAV(bytes.NewReader(data), f)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(raw[:4]) != "RIFF" || string(raw[8:16]) != "WAVEfmt " || string(raw[36:40]) != "data" {
		t.Fatalf("bad WAV header % x", raw[:pcm.WAVHeaderSize])
	}
	if got := binary.LittleEndian.Uint32(raw[40:44]); int(got) != len(raw)-pcm.WAVHeaderSize {
		t.Fatalf("data size %d, file holds %d", got, len(raw)-pcm.WAVHeaderSize)
	}
	audio := make([]int16, (len(raw)-pcm.WAVHeaderSize)/2)
	for i := range audio {
		audio[i] = int16(binary.LittleEndian.Uint16(raw[pcm.WAVHeaderSize+2*i:]))
	}
	return audio, res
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
	data, res := encode(t, audio, 441)
	if want := time.Duration(n) * time.Second / 48000; res.Duration != want {
		t.Fatalf("encoded duration %v, want %v", res.Duration, want)
	}
	if len(res.Waveform) != 30 {
		t.Fatalf("waveform points %d, want 30", len(res.Waveform))
	}
	if res.Waveform[2] > 200 || res.Waveform[27] < 900 {
		t.Fatalf("waveform lost the shape: %v", res.Waveform)
	}

	out, dres := decode(t, data)
	if want := n / 2; len(out) != want {
		t.Fatalf("decoded %d samples, want %d", len(out), want)
	}
	if diff := dres.Duration - res.Duration; diff < -time.Millisecond || diff > time.Millisecond {
		t.Fatalf("decoded duration %v, encoded %v", dres.Duration, res.Duration)
	}
	var loud float64
	for _, s := range out[len(out)-12000:] {
		loud += float64(s) * float64(s)
	}
	if math.Sqrt(loud/12000) < 5000 {
		t.Fatalf("decoded tone too quiet: rms %f", math.Sqrt(loud/12000))
	}
	if dres.Waveform[27] < 900 {
		t.Fatalf("decoded waveform lost the shape: %v", dres.Waveform)
	}

	var wav bytes.Buffer
	wav.Write(pcm.WAVHeader(PlaybackRate, len(out)))
	for _, s := range out {
		wav.Write(binary.LittleEndian.AppendUint16(nil, uint16(s)))
	}
	wres, err := WAVWaveform(&wav)
	if err != nil {
		t.Fatal(err)
	}
	if wres.Duration != dres.Duration || !slices.Equal(wres.Waveform, dres.Waveform) {
		t.Fatalf("WAVWaveform = %+v, DecodeWAV measured %+v", wres, dres)
	}
	if _, err := WAVWaveform(bytes.NewReader(make([]byte, pcm.WAVHeaderSize))); err == nil {
		t.Fatal("WAVWaveform read a header of zeros")
	}
}

func TestEncoderCapsAtMaxDuration(t *testing.T) {
	enc, err := NewEncoder(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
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

func TestEncoderEmpty(t *testing.T) {
	enc, err := NewEncoder(&bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := enc.Close(); !errors.Is(err, ErrEmpty) {
		t.Fatalf("Close = %v, want ErrEmpty", err)
	}
}

func TestDecodeRejectsTruncatedHeader(t *testing.T) {
	data, _ := encode(t, tone(48000, func(int) float64 { return 1 }), 960)
	f, err := os.Create(filepath.Join(t.TempDir(), "out.wav"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := DecodeWAV(bytes.NewReader(data[:20]), f); err == nil {
		t.Fatal("DecodeWAV accepted a cut OpusHead")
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
