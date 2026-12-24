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
	"github.com/pion/webrtc/v4"

	"crychic/internal/mediacodec/opus"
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

// screenStreamPrefix marks the identities of screen-share audio streams so
// they stay distinct from the same member's microphone stream.
const screenStreamPrefix = "screen:"

func screenIdentity(identity string) string { return screenStreamPrefix + identity }

// remoteStream plays one member's audio track; RTP packets arrive on its own goroutine.
type remoteStream struct {
	track       *webrtc.TrackRemote
	identity    string
	screenAudio bool
	channels    int
	decrypt     frameDecryptor

	mu sync.Mutex
	jb *jitterbuffer.JitterBuffer

	// A render callback may still hold the previous stream list after removal.
	decMu sync.Mutex
	dec   *opus.Decoder

	// Owned by the render thread.
	misses           int
	loggedDecryptOK  bool
	loggedDecryptErr bool
	onDecrypt        func(err error)
	leveler          leveler
	// applied is the gain the last frame ended on, so the next one ramps from it.
	applied float32
	started bool

	// peer is the sender's volume, set once the stream matches a call member.
	peer atomic.Pointer[peerGain]

	level     atomic.Uint32
	encrypted bool
	ring      *keyRing
	conn      *sfuConn
	// muted reports whether the sender muted the track; nil when it cannot say.
	muted                                                                                   func() bool
	ssrc                                                                                    atomic.Uint32
	packetsReceived, bytesReceived, fecRecovered, plcConcealed, jitterResets, decryptErrors atomic.Uint64
	bufferedPackets                                                                         atomic.Int64
	decryptOK                                                                               atomic.Bool
}

func newRemoteStream(identity string, decrypt frameDecryptor) (*remoteStream, error) {
	dec, err := opus.NewDecoder(opus.Channels)
	if err != nil {
		return nil, err
	}
	return &remoteStream{
		identity: identity,
		channels: opus.Channels,
		decrypt:  decrypt, encrypted: decrypt != nil,
		jb:  jitterbuffer.New(jitterbuffer.WithMinimumPacketCount(jitterStartPackets)),
		dec: dec,
	}, nil
}

func newScreenAudioStream(identity string, decrypt frameDecryptor) (*remoteStream, error) {
	dec, err := opus.NewDecoder(opus.ScreenChannels)
	if err != nil {
		return nil, err
	}
	return &remoteStream{
		identity:    screenIdentity(identity),
		screenAudio: true,
		channels:    opus.ScreenChannels,
		decrypt:     decrypt, encrypted: decrypt != nil,
		jb:  jitterbuffer.New(jitterbuffer.WithMinimumPacketCount(jitterStartPackets)),
		dec: dec,
	}, nil
}

func (s *remoteStream) push(p *rtp.Packet) {
	s.mu.Lock()
	jb := s.jb
	s.mu.Unlock()
	s.ssrc.Store(p.SSRC)
	s.packetsReceived.Add(1)
	s.bytesReceived.Add(uint64(len(p.Payload)))
	s.bufferedPackets.Add(1)
	jb.Push(p)
}

// payload decrypts a packet's Opus frame; ok is false when it is unusable.
func (s *remoteStream) payload(p *rtp.Packet) (frame []byte, ok bool) {
	if s.decrypt == nil {
		return p.Payload, true
	}
	frame, err := s.decrypt.DecryptFrame(p.Payload)
	if err != nil {
		s.decryptErrors.Add(1)
		s.decryptOK.Store(false)
		if s.onDecrypt != nil && !s.loggedDecryptErr {
			s.loggedDecryptErr = true
			s.onDecrypt(err)
		}
		return nil, false
	}
	s.decryptOK.Store(true)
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
			s.jitterResets.Add(1)
			s.bufferedPackets.Store(0)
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
		if len(fec) > 0 {
			s.fecRecovered.Add(1)
		} else {
			s.plcConcealed.Add(1)
		}
		s.decode(fec, len(fec) > 0, mix)
		return
	}
	s.misses = 0
	if s.bufferedPackets.Add(-1) < 0 {
		s.bufferedPackets.CompareAndSwap(-1, 0)
	}
	frame, ok := s.payload(pkt)
	switch {
	case !ok:
		s.plcConcealed.Add(1)
		s.decode(nil, false, mix)
	case frame == nil:
		s.level.Store(0)
	default:
		s.decode(frame, false, mix)
	}
}

func (s *remoteStream) close() {
	s.decMu.Lock()
	defer s.decMu.Unlock()
	if s.dec != nil {
		_ = s.dec.Close()
		s.dec = nil
	}
}

func (s *remoteStream) decode(packet []byte, fec bool, mix []float32) {
	ch := s.channels
	if ch <= 0 {
		ch = opus.Channels
	}
	s.decMu.Lock()
	defer s.decMu.Unlock()
	if s.dec == nil {
		return
	}
	var pcm []float32
	var err error
	if fec || len(packet) == 0 {
		pcm, err = s.dec.DecodeLost(packet, opus.FrameSize)
	} else {
		pcm, err = s.dec.Decode(packet)
	}
	frames := len(pcm) / ch
	if err != nil || frames == 0 || frames > len(mix) {
		return
	}
	level := rms(pcm)
	s.level.Store(math.Float32bits(level))
	volume, autoLevel := s.peer.Load().gain()
	gain := volume
	if !s.screenAudio && autoLevel {
		gain *= s.leveler.next(level)
	} else {
		s.leveler = leveler{}
	}
	from := s.applied
	if !s.started {
		from, s.started = gain, true
	}
	s.applied = gain
	if from == 0 && gain == 0 {
		return
	}
	step := (gain - from) / float32(frames)
	if ch == 1 {
		for i, v := range pcm {
			mix[i] += v * (from + step*float32(i+1))
		}
		return
	}
	invCh := 1 / float32(ch)
	for i := range frames {
		var sum float32
		base := i * ch
		for c := range ch {
			sum += pcm[base+c]
		}
		mix[i] += sum * invCh * (from + step*float32(i+1))
	}
}

type remoteStreamStats struct {
	peer   CallPeerStreamStats
	stream *remoteStream
	ssrc   uint32
	bytes  uint64
}

func (s *remoteStream) statsSnapshot() remoteStreamStats {
	return remoteStreamStats{stream: s, ssrc: s.ssrc.Load(), bytes: s.bytesReceived.Load(), peer: CallPeerStreamStats{
		Identity: s.identity, Encrypted: s.encrypted, KeyIndex: -1, AudioLevel: s.Level(),
		PacketsReceived: s.packetsReceived.Load(), FECRecovered: s.fecRecovered.Load(), PLCConcealed: s.plcConcealed.Load(), JitterResets: s.jitterResets.Load(),
		DecryptOK: s.decryptOK.Load(), DecryptErrors: s.decryptErrors.Load(), JitterBufferMs: float64(max(0, s.bufferedPackets.Load()) * frameDuration.Milliseconds()),
	}}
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
