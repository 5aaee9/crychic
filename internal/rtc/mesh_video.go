// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"sync/atomic"
)

// Negotiate two independent, initially muted slots in the publisher's offer.
// Starting a share during ICE then needs no second offer or signalling race.
type meshVideo struct {
	tracks [len(videoFormats)]*webrtc.TrackLocalStaticRTP
	rtp.Payloader
	packetizer rtp.Packetizer
	format     videoCodec
	capture    atomic.Pointer[videoCapture]
}

func videoPayloader(format videoCodec) rtp.Payloader {
	switch format {
	case videoAV1:
		return &codecs.AV1Payloader{}
	case videoH264:
		return &codecs.H264Payloader{}
	case videoHEVC:
		return &codecs.H265Payloader{}
	case videoVP9:
		return &codecs.VP9Payloader{}
	case videoVP8:
		return &codecs.VP8Payloader{EnablePictureID: true}
	}
	panic("unknown video codec")
}

// ReplaceTrack keeps the SSRC. Share the sequence and timestamp space across
// codecs so the receiver accepts packets after a mid-call switch.
func (v *meshVideo) writeSample(format videoCodec, sample media.Sample) error {
	if v.Payloader == nil || format != v.format {
		v.format = format
		v.Payloader = videoPayloader(format)
	}
	for _, pkt := range v.packetizer.Packetize(sample.Data, uint32(sample.Duration.Seconds()*90000)) {
		if err := v.tracks[format].WriteRTP(pkt); err != nil {
			return err
		}
	}
	return nil
}
func (m *mesh) initVideo() error {
	for i, name := range []string{"camera", "screen"} {
		m.video[i].packetizer = rtp.NewPacketizerWithOptions(1200, &m.video[i], rtp.NewRandomSequencer(), 90000)
		for j, format := range videoFormats {
			t, err := webrtc.NewTrackLocalStaticRTP(format.capability, name, "crychic-"+name)
			if err != nil {
				return err
			}
			m.video[i].tracks[j] = t
		}
	}
	return nil
}
func (m *mesh) attachVideo(c *meshConn) error {
	for i := range m.video {
		v := &m.video[i]
		tr, err := c.pc.AddTransceiverFromTrack(v.tracks[videoVP8], webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
		if err != nil {
			return err
		}
		c.video[i] = tr
		go v.readFeedback(tr.Sender())
	}
	return nil
}
func (v *meshVideo) readFeedback(s *webrtc.RTPSender) {
	for {
		packets, _, err := s.ReadRTCP()
		if err != nil {
			return
		}
		if capture := v.capture.Load(); capture != nil {
			for _, p := range packets {
				capture.feedback(p)
			}
		}
	}
}
func (m *mesh) setVideo(kind state.CallStreamKind, capture *videoCapture) {
	m.video[kind].capture.Store(capture)
	m.do(func() {
		for _, c := range m.pubs {
			if c.switched {
				m.switchVideo(c, int(kind))
				m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlTrackMetadata, TrackMetadata: m.trackMetadata(c)})
			}
		}
	})
}
func (m *mesh) switchVideo(c *meshConn, i int) {
	tr := c.video[i]
	if tr == nil || tr.Sender().Track() == nil {
		return
	}
	m.bindVideo(tr.Sender(), i)
}
func meshCodec(current videoCodec, offered []webrtc.RTPCodecParameters) videoCodec {
	best := videoVP8
	for _, p := range offered {
		if c, ok := parseVideoCodec(p.MimeType); ok && c >= current && c < best {
			best = c
		}
	}
	return best
}
func (m *mesh) bindVideo(sender *webrtc.RTPSender, i int) {
	slot := &m.video[i]
	v := slot.capture.Load()
	if v == nil {
		return
	}
	current := videoCodec(v.codec.Load())
	if next := meshCodec(current, sender.GetParameters().Codecs); next != current {
		v.fallback(next)
		return
	}
	target := slot.tracks[current]
	if sender.Track() != target {
		if err := sender.ReplaceTrack(target); err != nil {
			if current < videoVP8 {
				v.fallback(current + 1)
			}
			m.log.Warn().Err(err).Msg("Cannot bind mesh video codec")
		}
	}
	v.force.Store(true)
}
func (m *mesh) consumeVideo(c *meshConn, meta rtcwire.ConsumptionMetadata) {
	for i, tr := range c.video {
		if tr == nil {
			continue
		}
		sender := tr.Sender()
		used := meta[tr.Mid()].Used()
		if used == (sender.Track() != nil) {
			continue
		}
		var t webrtc.TrackLocal
		if used {
			t = m.video[i].tracks[videoVP8]
		}
		if err := sender.ReplaceTrack(t); err != nil {
			m.log.Warn().Err(err).Msg("Cannot switch mesh video track")
		} else if used {
			m.bindVideo(sender, i)
		}
	}
}
func (m *mesh) remoteVideo(c *meshConn, mid string, t *webrtc.TrackRemote) {
	if m.onVideo == nil || mid == "" {
		return
	}
	info := c.tracks[mid]
	var kind state.CallStreamKind
	switch info.Purpose {
	case rtcwire.PurposeUserMedia:
		kind = state.CallStreamCamera
	case rtcwire.PurposeScreenshare:
		kind = state.CallStreamScreen
	default:
		return
	}
	if c.remoteVideo == nil {
		c.remoteVideo = make(map[string]*webrtc.TrackRemote)
	}
	if c.remoteVideo[mid] == t {
		return
	}
	c.remoteVideo[mid] = t
	feed := &videoFeed{identity: meshIdentity(c.peer.MemberID), track: t, CallStream: state.CallStream{MemberID: c.peer.MemberID, Kind: kind, Muted: info.Muted, Encrypted: true}}
	m.onVideo(feed, func() { _ = c.pc.WriteRTCP([]rtcp.Packet{&rtcp.PictureLossIndication{MediaSSRC: uint32(t.SSRC())}}) })
}
