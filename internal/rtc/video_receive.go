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
	"github.com/pion/rtp/codecs/av1/obu"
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
	feeds     []*videoFeed
	receivers map[*webrtc.TrackRemote]*videoFeed
	local     [2]*videoCapture
	active    bool
	intent    sync.Mutex
}
type videoFeed struct {
	state.CallStream
	track     *webrtc.TrackRemote
	identity  string
	conn      *sfuConn
	frame     *image.RGBA
	listeners map[chan struct{}]bool
	ctx       context.Context
	cancel    context.CancelFunc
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
func (k *call) registerVideoLocked(v *videoFeed) {
	v.ctx, v.cancel = context.WithCancel(k.ctx)
	if k.video.receivers == nil {
		k.video.receivers = make(map[*webrtc.TrackRemote]*videoFeed)
	}
	k.video.receivers[v.track] = v
}
func (k *call) stopVideoLocked(v *videoFeed) {
	if v.cancel != nil {
		v.cancel()
	}
	if v.track != nil && k.video.receivers[v.track] == v {
		delete(k.video.receivers, v.track)
	}
}
func (k *call) addVideo(v *videoFeed) {
	k.video.Lock()
	defer k.video.Unlock()
	k.addVideoLocked(v)
}
func (k *call) addVideoLocked(v *videoFeed) {
	if v.ctx != nil && v.ctx.Err() != nil {
		return
	}
	v.ID = fmt.Sprintf("%d:%s", v.Kind, v.MemberID)
	k.video.feeds = slices.DeleteFunc(k.video.feeds, func(old *videoFeed) bool {
		if old.ID != v.ID {
			return false
		}
		v.listeners = old.listeners
		if old != v {
			k.stopVideoLocked(old)
		}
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
	k.video.feeds = slices.DeleteFunc(k.video.feeds, func(v *videoFeed) bool {
		if !match(v) {
			return false
		}
		k.stopVideoLocked(v)
		return true
	})
	for _, v := range k.video.receivers {
		if match(v) {
			k.stopVideoLocked(v)
		}
	}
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
	k.log().Info().Str("source", pub.Source().String()).Str("codec", track.Codec().MimeType).Uint32("ssrc", uint32(track.SSRC())).Bool("encrypted", k.encrypted).Bool("muted", pub.IsMuted()).Msg("Video track subscribed")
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
	v := &videoFeed{CallStream: state.CallStream{Kind: kind, Encrypted: k.encrypted, Muted: pub.IsMuted()}, track: track, identity: id, conn: conn}
	k.video.Lock()
	k.registerVideoLocked(v)
	k.video.Unlock()
	go func() {
		defer k.releaseStream(id)
		k.receiveVideo(v, decrypt, func() { rp.WritePLI(track.SSRC()) })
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
	source := "CAMERA"
	if v.Kind == state.CallStreamScreen {
		source = "SCREEN_SHARE"
	}
	k.log().Info().Str("source", source).Str("codec", v.track.Codec().MimeType).Uint32("ssrc", uint32(v.track.SSRC())).Bool("encrypted", false).Bool("muted", v.Muted).Msg("Video track subscribed")
	k.video.Lock()
	k.registerVideoLocked(v)
	k.addVideoLocked(v)
	k.video.Unlock()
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

type videoErrorLog struct {
	last       time.Time
	suppressed int
}

const videoErrorLogInterval = 5 * time.Second

func videoKeyframe(codec videoCodec, data []byte, av1ReducedStill *bool) (keyframe, paramOnly bool) {
	if len(data) == 0 {
		return false, false
	}
	switch codec {
	case videoVP8:
		return data[0]&1 == 0, false
	case videoH264, videoHEVC:
		return annexBKeyframe(codec, data)
	case videoAV1:
		return av1Keyframe(data, av1ReducedStill)
	default:
		return false, false
	}
}

func annexBKeyframe(codec videoCodec, data []byte) (keyframe, paramOnly bool) {
	var hasKey, hasParam, hasVCL bool
	for i := 0; i+3 <= len(data); {
		if data[i] != 0 || data[i+1] != 0 {
			i++
			continue
		}
		nalStart := -1
		if data[i+2] == 1 {
			nalStart = i + 3
		} else if i+4 <= len(data) && data[i+2] == 0 && data[i+3] == 1 {
			nalStart = i + 4
		}
		if nalStart < 0 {
			i++
			continue
		}
		i = nalStart
		if nalStart >= len(data) {
			break
		}
		b := data[nalStart]
		if codec == videoH264 {
			switch b & 0x1F {
			case 5:
				hasKey, hasVCL = true, true
			case 1, 2, 3, 4:
				hasVCL = true
			case 7, 8:
				hasParam = true
			}
		} else {
			t := (b >> 1) & 0x3F
			switch {
			case t >= 16 && t <= 21:
				hasKey, hasVCL = true, true
			case t <= 31:
				hasVCL = true
			case t >= 32 && t <= 34:
				hasParam = true
			}
		}
	}
	return hasKey, hasParam && !hasVCL
}

func av1Keyframe(data []byte, reducedStill *bool) (keyframe, paramOnly bool) {
	var hasKey, hasParam, hasFrame bool
	for off := 0; off < len(data); {
		hdr, err := obu.ParseOBUHeader(data[off:])
		if err != nil {
			return false, false
		}
		off += hdr.Size()
		if off > len(data) {
			return false, false
		}
		size := len(data) - off
		if hdr.HasSizeField {
			v, n, err := obu.ReadLeb128(data[off:])
			if err != nil {
				return false, false
			}
			off += int(n)
			if v > uint(len(data)-off) {
				return false, false
			}
			size = int(v)
		}
		payload := data[off : off+size]
		off += size
		switch hdr.Type {
		case obu.OBUSequenceHeader:
			if len(payload) == 0 {
				return false, false
			}
			if reducedStill != nil {
				*reducedStill = payload[0]&0x08 != 0
			}
			hasParam = true
		case obu.OBUFrame, obu.OBUFrameHeader:
			hasFrame = true
			reduced := reducedStill != nil && *reducedStill
			if reduced || (len(payload) > 0 && payload[0]&0x80 == 0 && (payload[0]>>5)&3 == 0 && payload[0]&0x10 != 0) {
				hasKey = true
			}
		case obu.OBUTileGroup:
			hasFrame = true
		}
	}
	return hasKey, hasParam && !hasFrame
}

// receiveVideo reads RTP on its own goroutine so slow decoding cannot overflow
// the SRTP buffer; retransmits of packets dropped there fail replay protection.
func (k *call) receiveVideo(v *videoFeed, decrypt frameDecryptor, pli func()) {
	ctx := v.ctx
	samples := make(chan videoSample, 64)
	readErr := make(chan error, 1)
	go func() { readErr <- readVideoSamples(ctx, v.track, samples) }()
	var dec *govpx.VP8Decoder
	var hw *hardwareDecoder
	var mime string
	var codec videoCodec
	var av1ReducedStill bool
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
	firstFrame := false
	var decryptLog, decodeLog videoErrorLog
	fail := func(el *videoErrorLog, err error, msg string) {
		needKey = true
		now := time.Now()
		if !el.last.IsZero() && now.Sub(el.last) < videoErrorLogInterval {
			el.suppressed++
			return
		}
		suppressed := el.suppressed
		el.last = now
		el.suppressed = 0
		evt := k.log().Warn().Err(err).Str("codec", mime).Uint32("ssrc", uint32(v.track.SSRC())).Bool("encrypted", decrypt != nil)
		if suppressed > 0 {
			evt = evt.Int("suppressed", suppressed)
		}
		evt.Msg(msg)
	}
	show := func(img *image.RGBA) {
		if !firstFrame {
			firstFrame = true
			b := img.Bounds()
			k.log().Info().Str("codec", mime).Uint32("ssrc", uint32(v.track.SSRC())).Bool("encrypted", decrypt != nil).Int("width", b.Dx()).Int("height", b.Dy()).Msg("First video frame decoded")
		}
		k.showFrame(v, img)
	}
loop:
	for {
		var sample videoSample
		var ok bool
		select {
		case <-ctx.Done():
			return
		case sample, ok = <-samples:
			if !ok {
				break loop
			}
		}
		if ctx.Err() != nil {
			return
		}
		if sample.mime != mime {
			closeDecoder()
			mime = sample.mime
			needKey = true
			av1ReducedStill = false
			codec, _ = parseVideoCodec(mime)
			var err error
			if codec == videoVP8 {
				dec, err = govpx.NewVP8Decoder(govpx.DecoderOptions{MaxWidth: 8192, MaxHeight: 8192})
			} else {
				hw, err = newHardwareDecoder(ctx, codec)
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
			k.video.Lock()
			if ctx.Err() != nil {
				k.video.Unlock()
				return
			}
			v.MemberID = member
			k.addVideoLocked(v)
			k.video.Unlock()
		}
		if ctx.Err() != nil {
			return
		}
		if sample.dropped {
			needKey = true
		}
		if needKey && time.Since(last) > time.Second {
			last = time.Now()
			pli()
		}
		if sample.dropped {
			continue
		}
		data := sample.data
		if decrypt != nil {
			var err error
			data, err = decrypt.DecryptFrame(data)
			if err != nil {
				fail(&decryptLog, err, "Video frame decrypt failed")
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
		if needKey {
			key, paramOnly := videoKeyframe(codec, data, &av1ReducedStill)
			if !key && !paramOnly {
				continue
			}
		}
		if hw != nil {
			img, err := hw.decode(data)
			if err != nil {
				fail(&decodeLog, err, "Video frame decode failed")
			} else if img != nil {
				needKey = false
				show(img)
			}
			continue
		}
		if err := dec.Decode(data); err != nil {
			fail(&decodeLog, err, "Video frame decode failed")
			continue
		}
		needKey = false
		if img, ok := dec.NextFrame(); ok {
			show(rgbaFrame(img))
		}
	}
	if err := <-readErr; err != nil && ctx.Err() == nil {
		k.log().Warn().Err(err).Str("codec", mime).Uint32("ssrc", uint32(v.track.SSRC())).Msg("Video RTP reader stopped")
	}
}

// readVideoSamples never blocks on the decoder; a full queue drops the frame
// and flags the next one so the decoder waits for a keyframe.
func readVideoSamples(ctx context.Context, track *webrtc.TrackRemote, out chan<- videoSample) error {
	defer close(out)
	var sb *samplebuilder.SampleBuilder
	var mime string
	dropped := false
	for ctx.Err() == nil {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			return err
		}
		if current := track.Codec().MimeType; current != mime {
			codec, ok := parseVideoCodec(current)
			if !ok {
				return nil
			}
			mime = current
			sb = videoSamples(codec)
		}
		sb.Push(pkt)
		for sample := sb.Pop(); sample != nil; sample = sb.Pop() {
			select {
			case <-ctx.Done():
				return nil
			case out <- videoSample{mime: mime, data: sample.Data, dropped: dropped || sample.PrevDroppedPackets > 0}:
				dropped = false
			default:
				dropped = true
			}
		}
	}
	return nil
}
