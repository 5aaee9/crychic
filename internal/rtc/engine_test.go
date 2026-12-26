// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"math"
	"testing"

	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/rtp"

	"crychic/internal/mediacodec/opus"
)

func tone(n, offset, rate int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = float32(0.4 * math.Sin(2*math.Pi*440*float64(offset+i)/float64(rate)))
	}
	return out
}

// loopback runs a captured tone through encode, frame encryption and decode.
func loopback(t *testing.T, rate, channels int, encrypt bool, drop func(seq int) bool) float64 {
	t.Helper()
	out := make(chan []byte, 200)
	e, err := newEngine(rate, channels, out)
	if err != nil {
		t.Fatal(err)
	}
	defer e.enc.Close()
	var enc interface{ EncryptFrame([]byte) ([]byte, error) }
	var dec frameDecryptor
	if encrypt {
		var sender, receiver keyRing
		key := newMediaKey(32)
		_ = sender.set(7, key)
		sender.use(7)
		_ = receiver.set(7, key)
		enc, _ = lksdk.NewFrameEncryptor(&sender, lksdk.CodecOpus)
		d, err := lksdk.NewFrameDecryptor(&receiver, lksdk.CodecOpus, nil)
		if err != nil {
			t.Fatal(err)
		}
		dec = d
	}
	s, err := newRemoteStream("peer", dec)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	e.addStream(s)

	block := rate / 100 // 10 ms device blocks
	for i := range 100 {
		mono := tone(block, i*block, rate)
		buf := make([]float32, 0, block*channels)
		for _, v := range mono {
			for range channels {
				buf = append(buf, v)
			}
		}
		e.onCapture(buf)
	}
	close(out)
	seq := 0
	for pkt := range out {
		if encrypt {
			pkt, err = enc.EncryptFrame(pkt)
			if err != nil {
				t.Fatal(err)
			}
		}
		if !drop(seq) {
			s.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(seq), Timestamp: uint32(seq * opus.FrameSize)}, Payload: pkt})
		}
		seq++
	}
	if seq < 45 {
		t.Fatalf("only %d packets from a second of audio", seq)
	}
	var energy float64
	render := make([]float32, block*channels)
	for range 80 {
		n := e.onRender(render)
		if n != block {
			t.Fatalf("rendered %d frames, want %d", n, block)
		}
		for _, v := range render {
			energy += float64(v * v)
		}
	}
	return energy / float64(80*len(render))
}

func TestEngineLoopback(t *testing.T) {
	none := func(int) bool { return false }
	if got := loopback(t, 48000, 1, false, none); got < 0.02 {
		t.Fatalf("plain: energy %f", got)
	}
	if got := loopback(t, 48000, 1, true, none); got < 0.02 {
		t.Fatalf("encrypted: energy %f", got)
	}
	if got := loopback(t, 16000, 2, true, none); got < 0.02 {
		t.Fatalf("16 kHz stereo device: energy %f", got)
	}
	// Every fifth packet lost still plays through concealment and FEC.
	if got := loopback(t, 48000, 1, true, func(seq int) bool { return seq%5 == 4 }); got < 0.015 {
		t.Fatalf("lossy: energy %f", got)
	}
}

func TestStreamWrongKeyIsSilent(t *testing.T) {
	var sender, receiver keyRing
	_ = sender.set(0, newMediaKey(32))
	_ = receiver.set(0, newMediaKey(32))
	enc, _ := lksdk.NewFrameEncryptor(&sender, lksdk.CodecOpus)
	dec, _ := lksdk.NewFrameDecryptor(&receiver, lksdk.CodecOpus, nil)
	s, err := newRemoteStream("p", dec)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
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
		ct, _ := enc.EncryptFrame(packet)
		s.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(i)}, Payload: ct})
	}
	mix := make([]float32, opus.FrameSize)
	var energy float64
	for range 10 {
		s.next(mix)
	}
	for _, v := range mix {
		energy += float64(v * v)
	}
	if energy/float64(len(mix)) > 0.01 {
		t.Fatalf("undecryptable audio played: %f", energy)
	}
}

func TestRemoteStreamDecryptHookOnce(t *testing.T) {
	var sender, receiver keyRing
	key := newMediaKey(32)
	_ = sender.set(0, key)
	sender.use(0)
	enc, _ := lksdk.NewFrameEncryptor(&sender, lksdk.CodecOpus)
	dec, _ := lksdk.NewFrameDecryptor(&receiver, lksdk.CodecOpus, nil)
	s, err := newRemoteStream("p", dec)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var errCount, okCount int
	s.onDecrypt = func(err error) {
		if err != nil {
			errCount++
		} else {
			okCount++
		}
	}
	encoder, err := opus.NewEncoder()
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()

	pushFrames := func(start, count int) {
		for i := start; i < start+count; i++ {
			packet, err := opus.Encode(encoder, tone(opus.FrameSize, i*opus.FrameSize, opus.SampleRate))
			if err != nil {
				t.Fatal(err)
			}
			ct, _ := enc.EncryptFrame(packet)
			s.push(&rtp.Packet{Header: rtp.Header{SequenceNumber: uint16(i)}, Payload: ct})
		}
	}
	mix := make([]float32, opus.FrameSize)
	pushFrames(0, 6)
	for range 6 {
		s.next(mix)
	}
	if errCount != 1 || okCount != 0 {
		t.Fatalf("before key: errCount=%d okCount=%d, want 1, 0", errCount, okCount)
	}
	_ = receiver.set(0, key)
	pushFrames(6, 6)
	for range 6 {
		s.next(mix)
	}
	if errCount != 1 || okCount != 1 {
		t.Fatalf("after key: errCount=%d okCount=%d, want 1, 1", errCount, okCount)
	}
}
