// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"sync"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/thesyncim/gopus"

	"crychic/internal/mediacodec/opus"
	"crychic/internal/mediacodec/pcm"
)

// screenAudioPublisher encodes captured system audio as 48 kHz stereo Opus
// and publishes it separately from the microphone on SFU and full mesh.
type screenAudioPublisher struct {
	k   *call
	ctx context.Context

	mu       sync.Mutex
	closed   bool
	enc      *gopus.Encoder
	packet   []byte
	resRate  int
	resL     *pcm.Resampler
	resR     *pcm.Resampler
	tmpL     []float32
	tmpR     []float32
	bufL     []float32
	bufR     []float32
	stereo   []float32
	conn     *sfuConn
	track    *lksdk.LocalTrack
	sid      string
	meshSent bool
}

func newScreenAudioPublisher(k *call, ctx context.Context) (*screenAudioPublisher, error) {
	enc, err := opus.NewScreenEncoder()
	if err != nil {
		return nil, err
	}
	return &screenAudioPublisher{
		k:      k,
		ctx:    ctx,
		enc:    enc,
		packet: make([]byte, opus.MaxPacket),
		stereo: make([]float32, opus.FrameSize*opus.ScreenChannels),
	}, nil
}

func (p *screenAudioPublisher) onFrame(f screencapture.AudioFrame) {
	if p.ctx.Err() != nil || f.SampleRate <= 0 || f.Channels <= 0 {
		return
	}
	frames := len(f.Samples) / f.Channels
	if frames <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.tmpL = p.tmpL[:0]
	p.tmpR = p.tmpR[:0]
	if f.Channels == 1 {
		p.tmpL = append(p.tmpL, f.Samples[:frames]...)
		p.tmpR = append(p.tmpR, f.Samples[:frames]...)
	} else {
		for i := range frames {
			base := i * f.Channels
			p.tmpL = append(p.tmpL, f.Samples[base])
			p.tmpR = append(p.tmpR, f.Samples[base+1])
		}
	}
	if f.SampleRate != opus.SampleRate {
		if p.resRate != f.SampleRate {
			p.resRate = f.SampleRate
			p.resL = pcm.NewResampler(f.SampleRate, opus.SampleRate)
			p.resR = pcm.NewResampler(f.SampleRate, opus.SampleRate)
		}
		p.bufL = p.resL.Process(p.tmpL, p.bufL)
		p.bufR = p.resR.Process(p.tmpR, p.bufR)
	} else {
		p.bufL = append(p.bufL, p.tmpL...)
		p.bufR = append(p.bufR, p.tmpR...)
	}

	for len(p.bufL) >= opus.FrameSize && len(p.bufR) >= opus.FrameSize {
		for i := range opus.FrameSize {
			p.stereo[i*2] = p.bufL[i]
			p.stereo[i*2+1] = p.bufR[i]
		}
		p.bufL = append(p.bufL[:0], p.bufL[opus.FrameSize:]...)
		p.bufR = append(p.bufR[:0], p.bufR[opus.FrameSize:]...)

		n, err := p.enc.Encode(p.stereo, p.packet)
		if err != nil || n <= 0 {
			continue
		}
		p.sendLocked(p.packet[:n])
	}
}

func (p *screenAudioPublisher) sendLocked(pkt []byte) {
	if p.ctx.Err() != nil {
		return
	}
	k := p.k
	k.mu.Lock()
	conn := k.publish
	k.mu.Unlock()
	if p.conn != conn {
		p.closeSFULocked()
		if conn != nil {
			if err := p.publishSFULocked(conn); err != nil {
				k.log().Warn().Err(err).Msg("Cannot publish screen share audio")
			}
		}
	}
	if p.track != nil {
		if err := p.track.WriteSample(media.Sample{Data: pkt, Duration: frameDuration}, nil); err != nil {
			k.log().Debug().Err(err).Msg("Failed to write screen share audio sample")
			p.closeSFULocked()
		}
	}
	if k.mesh != nil {
		if !p.meshSent {
			p.meshSent = true
			k.mesh.setScreenAudio(true)
		}
		k.mesh.writeScreenAudio(pkt)
	}
}

func (p *screenAudioPublisher) publishSFULocked(conn *sfuConn) error {
	var opts []lksdk.LocalTrackOptions
	encryption := livekit.Encryption_NONE
	if p.k.encrypted {
		enc, err := lksdk.NewFrameEncryptor(&p.k.own, lksdk.CodecOpus)
		if err != nil {
			return err
		}
		opts = append(opts, lksdk.WithFrameEncryptor(enc))
		encryption = livekit.Encryption_GCM
	}
	track, err := lksdk.NewLocalSampleTrack(opusCapability, opts...)
	if err != nil {
		return err
	}
	pub, err := conn.room.LocalParticipant.PublishTrack(track, &lksdk.TrackPublicationOptions{
		Name:       "screen-audio",
		Source:     livekit.TrackSource_SCREEN_SHARE_AUDIO,
		Encryption: encryption,
	})
	if err != nil {
		_ = track.Close()
		return err
	}
	p.conn, p.track, p.sid = conn, track, pub.SID()
	return nil
}

func (p *screenAudioPublisher) closeSFULocked() {
	if p.track != nil {
		_ = p.track.Close()
		if p.conn != nil && p.sid != "" {
			_ = p.conn.room.LocalParticipant.UnpublishTrack(p.sid)
		}
		p.conn, p.track, p.sid = nil, nil, ""
	}
}

func (p *screenAudioPublisher) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.closeSFULocked()
	meshSent := p.meshSent
	p.meshSent = false
	p.mu.Unlock()
	if meshSent && p.k.mesh != nil {
		p.k.mesh.setScreenAudio(false)
	}
}
