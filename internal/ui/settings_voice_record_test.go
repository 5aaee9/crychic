// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/mediacodec/pcm"
)

func TestFinishWAVWritesPCMHeader(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "recording-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(make([]byte, 8)); err != nil {
		t.Fatal(err)
	}
	if err := finishWAV(f, 8); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data[0:4]); got != "RIFF" {
		t.Fatalf("container = %q", got)
	}
	if got := string(data[8:12]); got != "WAVE" {
		t.Fatalf("format = %q", got)
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != 48000 {
		t.Fatalf("sample rate = %d", got)
	}
	if got := binary.LittleEndian.Uint16(data[22:24]); got != 1 {
		t.Fatalf("channels = %d", got)
	}
	if got := binary.LittleEndian.Uint32(data[40:44]); got != 8 {
		t.Fatalf("data size = %d", got)
	}
}

func writeWAVFixture(t *testing.T, dir, name string, d time.Duration) string {
	t.Helper()
	path := filepath.Join(dir, name)
	samples := int(d * 48000 / time.Second)
	buf := make([]byte, 0, pcm.WAVHeaderSize+samples*2)
	buf = append(buf, pcm.WAVHeader(48000, samples)...)
	for i := range samples {
		s := int16(12000 * math.Sin(2*math.Pi*440*float64(i)/48000))
		buf = binary.LittleEndian.AppendUint16(buf, uint16(s))
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAudioPlayerLifecycleAndNoGoroutineLeak(t *testing.T) {
	wavPath := writeWAVFixture(t, t.TempDir(), "test.wav", 2*time.Second)
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))

	var ap *audioPlayer
	var out *testAudioOutput
	var lastState playbackState
	var openErr error

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ap, err = openAudioPlayer(cx, wavPath, audioPlayerOptions{
			Device: "headphones",
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (audioOutput, error) {
				out = newTestAudioOutput(clk, cfg)
				return out, nil
			},
			OnState: func(st playbackState) { lastState = st },
		})
		openErr = err
		return core.View{}
	}, nsgotest.Clock(clk))
	app.Settle()

	if openErr != nil {
		t.Fatalf("openAudioPlayer: %v", openErr)
	}
	if out == nil || out.cfg.Device != "headphones" {
		t.Fatalf("output device = %v, want headphones", out)
	}

	// The player opens the file on its own goroutines.
	app.WaitUntil(5*time.Second, func() bool { return ap.State().Duration > 0 })
	baseGoroutines := runtime.NumGoroutine()

	// Play and advance 1s.
	if err := ap.Play(); err != nil {
		t.Fatalf("Play: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ap.State().Buffering })
	advanceAudio(app, ap, time.Second)
	// The player's position follows what the output played on its own
	// presenter's ticks.
	app.WaitUntil(2*time.Second, func() bool { return ap.State().Position >= 900*time.Millisecond })
	if st := ap.State(); !st.Playing || st.Position < 900*time.Millisecond || st.Position > 1100*time.Millisecond {
		t.Fatalf("state after 1s = %+v, want playing ~1s", st)
	}

	// Pause holds position while output stays open (silence).
	ap.Pause()
	posAtPause := ap.State().Position
	app.Advance(500 * time.Millisecond)
	if lastState.Playing || lastState.Position != posAtPause {
		t.Fatalf("state while paused = %+v, want paused at %v", lastState, posAtPause)
	}
	if out.closed {
		t.Fatal("audio output closed during pause")
	}

	// Seek while paused updates position without resuming.
	ap.Seek(1500 * time.Millisecond)
	app.WaitUntil(5*time.Second, func() bool { return !ap.State().Buffering })
	if st := ap.State(); st.Playing || st.Position < 1400*time.Millisecond || st.Position > 1600*time.Millisecond {
		t.Fatalf("state after paused seek = %+v, want paused ~1.5s", st)
	}

	// Resume and play to end.
	if err := ap.Play(); err != nil {
		t.Fatalf("Play after seek: %v", err)
	}
	advanceAudio(app, ap, time.Second)
	// The next poll reports the end.
	app.Advance(audioPollInterval)
	if !lastState.Ended || lastState.Playing {
		t.Fatalf("state after end = %+v, want ended", lastState)
	}

	// Close is idempotent, closes output, and leaves no decode goroutines.
	ap.Close()
	ap.Close()
	if !out.closed {
		t.Fatal("audio output not closed after Close")
	}
	// Allow scheduler to reap finished decode goroutine.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseGoroutines && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := runtime.NumGoroutine(); got > baseGoroutines {
		t.Fatalf("goroutines after Close = %d, want <= %d", got, baseGoroutines)
	}
}
