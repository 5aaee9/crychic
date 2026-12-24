// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"testing"

	"github.com/pion/rtp"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/mediacodec/opus"
)

func dbGain(db float64) float32 { return float32(math.Pow(10, db/20)) }

func TestLevelerBalancesSpeech(t *testing.T) {
	var quiet leveler
	var g float32
	for range 300 {
		g = quiet.next(0.02)
	}
	if want := dbGain(levelMaxDB); math.Abs(float64(g-want)) > 0.05 {
		t.Fatalf("quiet speaker gain %f, want the %f ceiling", g, want)
	}

	var loud leveler
	for range 10 {
		g = loud.next(0.5)
	}
	if g > dbGain(levelMinDB)*1.1 {
		t.Fatalf("loud speaker still at %f after 200 ms", g)
	}
}

func TestLevelerHoldsThroughSilence(t *testing.T) {
	// Silence leaves the gain where continued speech at the same level would.
	var l, talking leveler
	for range 300 {
		l.next(0.03)
		talking.next(0.03)
	}
	for range 100 {
		if g, speech := l.next(0.001), talking.next(0.03); g != speech {
			t.Fatalf("silence moved the gain from %f to %f", speech, g)
		}
	}
	var fresh leveler
	if g := fresh.next(0.001); g != 1 {
		t.Fatalf("silence before any speech boosted to %f", g)
	}
}

func TestSoftLimitStaysBelowFullScale(t *testing.T) {
	if softLimit(0.5) != 0.5 {
		t.Fatal("quiet sample changed")
	}
	prev := float32(0)
	for v := float32(0); v < 4; v += 0.01 {
		y := softLimit(v)
		if y > 1 || y < prev || softLimit(-v) != -y {
			t.Fatalf("softLimit(%f) = %f after %f", v, y, prev)
		}
		prev = y
	}
}

func TestPeerVolumeFollowsUser(t *testing.T) {
	c := &Controller{log: zerolog.Nop()}
	user := id.UserID("@a:example.org")
	c.SetPeerVolume(user, 0)
	c.SetPeerAutoLevel(false)

	play := func() float64 {
		s, err := newRemoteStream("p", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		s.peer.Store(c.mix.peer(user))
		encoder, err := opus.NewEncoder()
		if err != nil {
			t.Fatal(err)
		}
		defer encoder.Close()

		for i := range 10 {
			packet, err := opus.Encode(encoder, tone(opus.FrameSize, i*opus.FrameSize, opus.SampleRate))
			if err != nil {
				t.Fatal(err)
			}
			s.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(i)}, Payload: packet})
		}
		var energy float64
		mix := make([]float32, opus.FrameSize)
		for range 10 {
			clear(mix)
			s.next(mix)
			for _, v := range mix {
				energy += float64(v * v)
			}
		}
		return energy
	}
	if e := play(); e != 0 {
		t.Fatalf("muted user's new stream played energy %f", e)
	}
	c.SetPeerVolume(user, 1)
	full := play()
	c.SetPeerVolume(user, 0.5)
	if half := play(); half > full*0.4 || half < full*0.1 {
		t.Fatalf("half volume energy %f against %f", half, full)
	}
}
