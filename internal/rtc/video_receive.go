// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/state"
	"fmt"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media/samplebuilder"
	"github.com/thesyncim/govpx"
	"image"
	"slices"

	"sync"
	"time"
)

// Frames stay outside ActiveCall. Stage and dock share one immutable snapshot.
type videoFeeds struct {
	sync.Mutex
	feeds  []*videoFeed
	local  [2]*videoCapture
	active bool
	intent sync.Mutex
}
type videoFeed struct {
	state.CallStream
	track     *webrtc.TrackRemote
	identity  string
	conn      *sfuConn
	frame     *image.RGBA
	listeners map[chan struct{}]bool
}

func (k *call) videoStateLocked() {
	var streams []state.CallStream
	for _, v := range k.video.feeds {
		if v.frame != nil {
			streams = append(streams, v.CallStream)
		}
	}
	k.ctl.update(func(st *state.ActiveCall) {
		if k.ctl.call == k {
			st.Streams = streams
		}
	})
}
func (k *call) showFrame(v *videoFeed, frame *image.RGBA) {
	k.video.Lock()
	defer k.video.Unlock()
	if !slices.Contains(k.video.feeds, v) || v.Muted || k.ctx.Err() != nil {
		return
	}
	size := frame.Bounds().Size()
	changed := v.frame == nil || v.Width != size.X || v.Height != size.Y
	v.frame = frame
	v.Width, v.Height = size.X, size.Y
	if changed {
		k.videoStateLocked()
	}
	for ch := range v.listeners {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
func (k *call) addVideo(v *videoFeed) {
	k.video.Lock()
	defer k.video.Unlock()
	v.ID = fmt.Sprintf("%d:%s", v.Kind, v.MemberID)
	k.video.feeds = slices.DeleteFunc(k.video.feeds, func(old *videoFeed) bool {
		if old.ID != v.ID {
			return false
		}
		v.listeners = old.listeners
		return true
	})
	if v.listeners == nil {
		v.listeners = make(map[chan struct{}]bool)
	}
	k.video.feeds = append(k.video.feeds, v)
}
func (k *call) removeVideo(match func(*videoFeed) bool) {
	k.video.Lock()
	defer k.video.Unlock()
	n := len(k.video.feeds)
	k.video.feeds = slices.DeleteFunc(k.video.feeds, match)
	if n != len(k.video.feeds) {
		k.videoStateLocked()
	}
}
func (k *call) muteVideo(track *webrtc.TrackRemote, muted bool) {
	k.video.Lock()
	defer k.video.Unlock()
	for _, v := range k.video.feeds {
		if v.track == track && v.Muted != muted {
			v.Muted = muted
			if muted {
				v.frame = nil
			}
			k.videoStateLocked()
		}
	}
}

// WatchVideo coalesces notifications while a view is busy. The returned reader
// resolves replacements by logical stream ID rather than publication SID.
func (c *Controller) WatchVideo(id string, notify chan struct{}) (func() *image.RGBA, func()) {
	k := c.current()
	if k == nil {
		return nil, nil
	}
	k.video.Lock()
	defer k.video.Unlock()
	for _, v := range k.video.feeds {
		if v.ID == id {
			listeners := v.listeners
			listeners[notify] = true
			return func() *image.RGBA {
				k.video.Lock()
				defer k.video.Unlock()
				for _, f := range k.video.feeds {
					if f.ID == id {
						return f.frame
					}
				}
				return nil
			}, func() { k.video.Lock(); delete(listeners, notify); k.video.Unlock() }
		}
	}
	return nil, nil
}
func (k *call) sfuVideo(conn *sfuConn, track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
	var kind state.CallStreamKind
	switch pub.Source() {
	case livekit.TrackSource_CAMERA:
		kind = state.CallStreamCamera
	case livekit.TrackSource_SCREEN_SHARE:
		kind = state.CallStreamScreen
	default:
		return
	}
	if k.encrypted && (pub.TrackInfo() == nil || pub.TrackInfo().Encryption != livekit.Encryption_GCM) {
		return
	}
	codec, ok := parseVideoCodec(track.Codec().MimeType)
	if !ok || k.encrypted && codec == videoAV1 {
		return
	}
	id := rp.Identity()
	k.log().Info().Str("source", pub.Source().String()).Str("codec", track.Codec().MimeType).Uint32("ssrc", uint32(track.SSRC())).Bool("encrypted", k.encrypted).Msg("Video track subscribed")
	ring := k.retainStream(id, k.encrypted)
	var decrypt frameDecryptor
	if k.encrypted {
		open := openVP8
		switch codec {
		case videoH264:
			open = e2ee.DecryptGCMH264SampleCustomCipher
		case videoHEVC:
			open = e2ee.DecryptGCMH265SampleCustomCipher
		}
		decrypt = e2ee.NewGCMFrameDecryptor(ring, open, conn.room.SifTrailer())
	}
	go func() {
		defer k.releaseStream(id)
		k.receiveVideo(&videoFeed{CallStream: state.CallStream{Kind: kind, Encrypted: k.encrypted, Muted: pub.IsMuted()}, track: track, identity: id, conn: conn}, decrypt, func() { rp.WritePLI(track.SSRC()) })
	}()
}
func (k *call) videoMember(v *videoFeed) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, ok := k.members[v.identity]
	if !ok {
		return ""
	}
	if v.conn != nil && (k.session.SFUKey(m.SFU) != v.conn.url || k.conns[v.conn.url] != v.conn) {
		return ""
	}
	return m.MemberID
}

// Register on the mesh event loop so mute updates cannot race the first sample.
func (k *call) meshVideoTrack(v *videoFeed, pli func()) {
	k.addVideo(v)
	go k.receiveVideo(v, nil, pli)
}
func videoSamples(codec videoCodec) *samplebuilder.SampleBuilder {
	var dep rtp.Depacketizer
	switch codec {
	case videoAV1:
		dep = &codecs.AV1Depacketizer{}
	case videoH264:
		dep = &codecs.H264Packet{}
	case videoHEVC:
		dep = &codecs.H265Depacketizer{}
	case videoVP8:
		dep = &codecs.VP8Packet{}
	}
	return samplebuilder.New(2048, dep, 90000, samplebuilder.WithMaxTimeDelay(200*time.Millisecond))
}

// videoSample carries one assembled frame from the RTP reader to the decoder.
type videoSample struct {
	mime    string
	data    []byte
	dropped bool
}

// receiveVideo reads RTP on its own goroutine so slow decoding cannot overflow
// the SRTP buffer; retransmits of packets dropped there fail replay protection.
func (k *call) receiveVideo(v *videoFeed, decrypt frameDecryptor, pli func()) {
	samples := make(chan videoSample, 64)
	go readVideoSamples(k.ctx, v.track, samples)
	var dec *govpx.VP8Decoder
	var hw *hardwareDecoder
	var mime string
	closeDecoder := func() {
		if dec != nil {
			dec.Close()
			dec = nil
		}
		if hw != nil {
			hw.Close()
			hw = nil
		}
	}
	defer closeDecoder()
	defer k.removeVideo(func(old *videoFeed) bool { return old == v })
	var last time.Time
	needKey := true
	var decryptLogged, decodeLogged bool
	fail := func(logged *bool, err error, msg string) {
		needKey = true
		if !*logged {
			*logged = true
			k.log().Warn().Err(err).Str("codec", mime).Uint32("ssrc", uint32(v.track.SSRC())).Bool("encrypted", decrypt != nil).Msg(msg)
		}
	}
	for sample := range samples {
		if k.ctx.Err() != nil {
			return
		}
		if sample.mime != mime {
			closeDecoder()
			mime = sample.mime
			needKey = true
			codec, _ := parseVideoCodec(mime)
			var err error
			if codec == videoVP8 {
				dec, err = govpx.NewVP8Decoder(govpx.DecoderOptions{MaxWidth: 8192, MaxHeight: 8192})
			} else {
				hw, err = newHardwareDecoder(k.ctx, codec)
			}
			if err != nil {
				k.log().Warn().Err(err).Str("codec", mime).Msg("Video decoder unavailable")
				return
			}
		}
		member := k.videoMember(v)
		if member == "" {
			needKey = true
			continue
		}
		if v.MemberID == "" {
			v.MemberID = member
			k.addVideo(v)
		}
		if sample.dropped {
			needKey = true
		}
		if needKey && time.Since(last) > time.Second {
			last = time.Now()
			pli()
		}
		data := sample.data
		if decrypt != nil {
			var err error
			data, err = decrypt.DecryptFrame(data)
			if err != nil {
				fail(&decryptLogged, err, "Video frame decrypt failed")
				continue
			}
			if len(data) == 0 {
				needKey = true
				continue
			}
		}
		if len(data) == 0 {
			continue
		}
		if hw != nil {
			img, err := hw.decode(data)
			if err != nil {
				fail(&decodeLogged, err, "Video frame decode failed")
			} else if img != nil {
				needKey = false
				k.showFrame(v, img)
			}
			continue
		}
		if needKey && data[0]&1 != 0 {
			continue
		}
		if err := dec.Decode(data); err != nil {
			fail(&decodeLogged, err, "Video frame decode failed")
			continue
		}
		needKey = false
		if img, ok := dec.NextFrame(); ok {
			k.showFrame(v, rgbaFrame(img))
		}
	}
}

// readVideoSamples never blocks on the decoder; a full queue drops the frame
// and flags the next one so the decoder waits for a keyframe.
func readVideoSamples(ctx context.Context, track *webrtc.TrackRemote, out chan<- videoSample) {
	defer close(out)
	var sb *samplebuilder.SampleBuilder
	var mime string
	dropped := false
	for ctx.Err() == nil {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		if current := track.Codec().MimeType; current != mime {
			codec, ok := parseVideoCodec(current)
			if !ok {
				return
			}
			mime = current
			sb = videoSamples(codec)
		}
		sb.Push(pkt)
		for sample := sb.Pop(); sample != nil; sample = sb.Pop() {
			select {
			case out <- videoSample{mime: mime, data: sample.Data, dropped: dropped || sample.PrevDroppedPackets > 0}:
				dropped = false
			default:
				dropped = true
			}
		}
	}
}
