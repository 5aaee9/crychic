// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"math"
	"sync"
	"sync/atomic"

	"github.com/pion/interceptor/pkg/jitterbuffer"
	"github.com/pion/rtp"
	"github.com/thesyncim/gopus"

	"crychic/internal/rtc/opus"
)

const (
	// jitterStartPackets is how much audio, in 20 ms packets, a stream buffers before playing.
	jitterStartPackets = 3
	// jitterGiveUp is how many frames in a row may be missing before the stream resets its buffer.
	jitterGiveUp = 10
)

// frameDecryptor removes LiveKit frame encryption; a nil frame means nothing to play.
type frameDecryptor interface {
	DecryptFrame(payload []byte) ([]byte, error)
}

// remoteStream plays one member's audio track; RTP packets arrive on its own goroutine.
type remoteStream struct {
	identity string
	decrypt  frameDecryptor

	mu sync.Mutex
	jb *jitterbuffer.JitterBuffer

	// Owned by the render thread.
	dec              *gopus.Decoder
	misses           int
	pcm              []float32
	loggedDecryptOK  bool
	loggedDecryptErr bool
	onDecrypt        func(err error)

	level atomic.Uint32
}

func newRemoteStream(identity string, decrypt frameDecryptor) (*remoteStream, error) {
	dec, err := opus.NewDecoder()
	if err != nil {
		return nil, err
	}
	return &remoteStream{
		identity: identity,
		decrypt:  decrypt,
		jb:       jitterbuffer.New(jitterbuffer.WithMinimumPacketCount(jitterStartPackets)),
		dec:      dec,
		pcm:      make([]float32, opus.FrameSize),
	}, nil
}

func (s *remoteStream) push(p *rtp.Packet) {
	s.mu.Lock()
	jb := s.jb
	s.mu.Unlock()
	jb.Push(p)
}

// payload decrypts a packet's Opus frame; ok is false when it is unusable.
func (s *remoteStream) payload(p *rtp.Packet) (frame []byte, ok bool) {
	if s.decrypt == nil {
		return p.Payload, true
	}
	frame, err := s.decrypt.DecryptFrame(p.Payload)
	if err != nil {
		if s.onDecrypt != nil && !s.loggedDecryptErr {
			s.loggedDecryptErr = true
			s.onDecrypt(err)
		}
		return nil, false
	}
	if s.onDecrypt != nil && !s.loggedDecryptOK {
		s.loggedDecryptOK = true
		s.onDecrypt(nil)
	}
	return frame, true
}

// next decodes the stream's next 20 ms into mix, concealing a missing frame.
func (s *remoteStream) next(mix []float32) {
	s.mu.Lock()
	jb := s.jb
	s.mu.Unlock()
	pkt, err := jb.Pop()
	switch {
	case errors.Is(err, jitterbuffer.ErrPopWhileBuffering):
		s.level.Store(0)
		return
	case err != nil:
		s.misses++
		if s.misses >= jitterGiveUp {
			s.mu.Lock()
			s.jb = jitterbuffer.New(jitterbuffer.WithMinimumPacketCount(jitterStartPackets))
			s.mu.Unlock()
			s.misses = 0
			s.level.Store(0)
			return
		}
		head := jb.PlayoutHead()
		jb.SetPlayoutHead(head + 1)
		var fec []byte
		if following, err := jb.PeekAtSequence(head + 1); err == nil {
			fec, _ = s.payload(following)
		}
		s.decode(fec, len(fec) > 0, mix)
		return
	}
	s.misses = 0
	frame, ok := s.payload(pkt)
	switch {
	case !ok:
		s.decode(nil, false, mix)
	case frame == nil:
		s.level.Store(0)
	default:
		s.decode(frame, false, mix)
	}
}

func (s *remoteStream) decode(packet []byte, fec bool, mix []float32) {
	n, err := s.dec.DecodeWithFEC(packet, s.pcm[:opus.FrameSize*opus.Channels], fec)
	if err != nil {
		return
	}
	n *= opus.Channels
	for i, v := range s.pcm[:n] {
		mix[i] += v
	}
	s.level.Store(math.Float32bits(rms(s.pcm[:n])))
}

func (s *remoteStream) Level() float32 { return math.Float32frombits(s.level.Load()) }

func rms(pcm []float32) float32 {
	if len(pcm) == 0 {
		return 0
	}
	var sum float64
	for _, v := range pcm {
		sum += float64(v * v)
	}
	return float32(math.Sqrt(sum / float64(len(pcm))))
}
