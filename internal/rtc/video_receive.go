// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"crychic/internal/state"
	"fmt"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"github.com/livekit/server-sdk-go/v2/pkg/samplebuilder"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4"
	"github.com/thesyncim/govpx"
	"image"
	"slices"
	"strings"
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
	id := rp.Identity()
	ring := k.retainStream(id, k.encrypted)
	var decrypt frameDecryptor
	if k.encrypted {
		decrypt = e2ee.NewGCMFrameDecryptor(ring, openVP8, conn.room.SifTrailer())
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
func (k *call) receiveVideo(v *videoFeed, decrypt frameDecryptor, pli func()) {
	if !strings.EqualFold(v.track.Codec().MimeType, webrtc.MimeTypeVP8) {
		k.log().Warn().Str("codec", v.track.Codec().MimeType).Msg("Unsupported video track")
		return
	}
	dec, err := govpx.NewVP8Decoder(govpx.DecoderOptions{MaxWidth: 3840, MaxHeight: 2160})
	if err != nil {
		return
	}
	defer dec.Close()
	defer k.removeVideo(func(old *videoFeed) bool { return old == v })
	sb := samplebuilder.New(128, &codecs.VP8Packet{}, 90000)
	var last time.Time
	needKey := true
	for k.ctx.Err() == nil {
		pkt, _, err := v.track.ReadRTP()
		if err != nil {
			return
		}
		sb.Push(pkt)
		for sample := sb.Pop(); sample != nil; sample = sb.Pop() {
			member := k.videoMember(v)
			if member == "" {
				needKey = true
				continue
			}
			if v.MemberID == "" {
				v.MemberID = member
				k.addVideo(v)
			}
			if needKey && time.Since(last) > time.Second {
				last = time.Now()
				pli()
			}
			data := sample.Data
			if decrypt != nil {
				data, err = decrypt.DecryptFrame(data)
				if err != nil || len(data) == 0 {
					needKey = true
					continue
				}
			}
			if len(data) == 0 || needKey && data[0]&1 != 0 {
				continue
			}
			if err := dec.Decode(data); err != nil {
				needKey = true
				continue
			}
			needKey = false
			if img, ok := dec.NextFrame(); ok {
				k.showFrame(v, rgbaFrame(img))
			}
		}
	}
}
