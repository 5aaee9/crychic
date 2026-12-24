// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"testing"

	"crychic/internal/mediacodec/opus"
)

func TestScreenAudioStreamCoexistsAndSkipsSpeaking(t *testing.T) {
	eng, err := newEngine(opus.SampleRate, 1, make(chan []byte, 4))
	if err != nil {
		t.Fatal(err)
	}
	defer eng.enc.Close()
	mic, err := newRemoteStream("alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer mic.close()
	screen, err := newScreenAudioStream("alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer screen.close()
	mic.level.Store(math.Float32bits(0.5))
	screen.level.Store(math.Float32bits(0.9))
	eng.addStream(mic)
	eng.addStream(screen)

	if got := len(*eng.streams.Load()); got != 2 {
		t.Fatalf("stream count = %d, want 2 (mic + screen audio)", got)
	}
	levels := eng.levels()
	if _, ok := levels[screenIdentity("alice")]; ok {
		t.Fatal("screen audio stream must not appear in speaking levels")
	}
	if levels["alice"] != 0.5 {
		t.Fatalf("mic level = %v, want 0.5", levels["alice"])
	}
}

func TestScreenAudioDecodeDownmixAndNoAutoLevel(t *testing.T) {
	enc, err := opus.NewScreenEncoder()
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	screen, err := newScreenAudioStream("alice", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer screen.close()
	// Set a quiet stereo tone so auto-leveling would boost it noticeably.
	pcm := make([]float32, opus.FrameSize*opus.ScreenChannels)
	for i := range opus.FrameSize {
		v := float32(0.05 * math.Sin(2*math.Pi*440*float64(i)/opus.SampleRate))
		pcm[i*2] = v
		pcm[i*2+1] = v
	}

	packet, err := opus.Encode(enc, pcm)
	if err != nil {
		t.Fatal(err)
	}
	var pm peerMix
	screen.peer.Store(pm.peer("@alice:example.org"))
	mix := make([]float32, opus.FrameSize)
	screen.decode(packet, false, mix)
	if screen.leveler != (leveler{}) {
		t.Fatal("screen audio stream must bypass the speech leveler")
	}
	var peak float32
	for _, v := range mix {
		if a := float32(math.Abs(float64(v))); a > peak {
			peak = a
		}
	}
	if peak < 0.01 || peak > 0.2 {
		t.Fatalf("decoded peak = %v, expected near 0.05 without auto-level boost", peak)
	}
}
