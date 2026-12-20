// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"sync/atomic"
)

// Negotiate two independent, initially muted slots in the publisher's offer.
// Starting a share during ICE then needs no second offer or signalling race.
type meshVideo struct {
	track, h264 *webrtc.TrackLocalStaticSample
	capture     atomic.Pointer[videoCapture]
}

func (m *mesh) initVideo() error {
	for i, name := range []string{"camera", "screen"} {
		t, err := webrtc.NewTrackLocalStaticSample(vp8Capability, name, "crychic-"+name)
		if err != nil {
			return err
		}
		m.video[i].track = t
		m.video[i].h264, err = webrtc.NewTrackLocalStaticSample(h264Capability, name, "crychic-"+name)
		if err != nil {
			return err
		}
	}
	return nil
}
func (m *mesh) attachVideo(c *meshConn) error {
	for i := range m.video {
		v := &m.video[i]
		tr, err := c.pc.AddTransceiverFromTrack(v.track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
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
func (m *mesh) bindVideo(sender *webrtc.RTPSender, i int) {
	slot := &m.video[i]
	v := slot.capture.Load()
	if v == nil {
		return
	}
	target := slot.track
	if v.hardware.Load() {
		target = slot.h264
		ok := false
		for _, codec := range sender.GetParameters().Codecs {
			if codec.MimeType == webrtc.MimeTypeH264 {
				ok = true
				break
			}
		}
		if !ok {
			v.software.Store(true)
			target = slot.track
		}
	}
	if sender.Track() != target {
		if err := sender.ReplaceTrack(target); err != nil {
			v.software.Store(true)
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
			t = m.video[i].track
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
