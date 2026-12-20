// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"

	"crychic/internal/netproxy"
)

func init() {
	// lksdk dials LiveKit signaling with websocket.DefaultDialer directly.
	websocket.DefaultDialer.Proxy = func(req *http.Request) (*url.URL, error) {
		return netproxy.Default().Proxy(req)
	}
}

const sfuConnectTimeout = 15 * time.Second

// sfuEvents is what a connection reports back to its call.
type sfuEvents struct {
	video             func(*sfuConn, *webrtc.TrackRemote, *lksdk.RemoteTrackPublication, *lksdk.RemoteParticipant)
	muteVideo         func(*webrtc.TrackRemote, bool)
	trackSubscribed   func(conn *sfuConn, identity string, encrypted, screenAudio bool, muted func() bool, track *webrtc.TrackRemote)
	trackUnsubscribed func(track *webrtc.TrackRemote)
	participantsSeen  func()
	quality           func(livekit.ConnectionQuality)
	disconnected      func(conn *sfuConn)
	reconnecting      func(bool)
}

// sfuConn is the connection to one LiveKit SFU of the call.
type sfuConn struct {
	rtpGetters
	host string
	url  string
	room *lksdk.Room
}

func connectSFU(ctx context.Context, url, endpoint, token string, ev sfuEvents, options ...lksdk.ConnectOption) (*sfuConn, error) {
	c := &sfuConn{url: url, host: sfuHostFromURL(endpoint)}
	factory, err := c.statsFactory()
	if err != nil {
		return nil, err
	}
	cb := lksdk.NewRoomCallback()
	cb.OnTrackSubscribed = func(track *webrtc.TrackRemote, pub *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if track.Kind() == webrtc.RTPCodecTypeVideo {
			ev.video(c, track, pub, rp)
			return
		}
		if track.Kind() != webrtc.RTPCodecTypeAudio || !strings.EqualFold(track.Codec().MimeType, webrtc.MimeTypeOpus) {
			return
		}
		src := pub.Source()
		if src != livekit.TrackSource_MICROPHONE && src != livekit.TrackSource_UNKNOWN && src != livekit.TrackSource_SCREEN_SHARE_AUDIO {
			return
		}
		encrypted := pub.TrackInfo() != nil && pub.TrackInfo().Encryption != livekit.Encryption_NONE
		ev.trackSubscribed(c, rp.Identity(), encrypted, src == livekit.TrackSource_SCREEN_SHARE_AUDIO, pub.IsMuted, track)
	}
	cb.OnTrackUnsubscribed = func(track *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, _ *lksdk.RemoteParticipant) {
		ev.trackUnsubscribed(track)
	}
	videoMute := func(pub lksdk.TrackPublication, _ lksdk.Participant) {
		if p, ok := pub.(*lksdk.RemoteTrackPublication); ok && p.Kind() == lksdk.TrackKindVideo {
			if t := p.TrackRemote(); t != nil {
				ev.muteVideo(t, p.IsMuted())
			}
		}
	}
	cb.OnTrackMuted = videoMute
	cb.OnTrackUnmuted = videoMute
	cb.OnParticipantConnected = func(*lksdk.RemoteParticipant) { ev.participantsSeen() }
	cb.OnParticipantDisconnected = func(*lksdk.RemoteParticipant) { ev.participantsSeen() }
	cb.OnConnectionQualityChanged = func(update *livekit.ConnectionQualityInfo, p lksdk.Participant) {
		if p.Identity() == c.room.LocalParticipant.Identity() {
			ev.quality(update.GetQuality())
		}
	}
	cb.OnReconnecting = func() { ev.reconnecting(true) }
	cb.OnReconnected = func() { ev.reconnecting(false) }
	cb.OnDisconnected = func() { ev.disconnected(c) }
	// Tracks can arrive before JoinWithContextAndToken returns, and their callbacks need c.room.
	c.room = lksdk.NewRoom(cb)
	ctx, cancel := context.WithTimeout(ctx, sfuConnectTimeout)
	defer cancel()
	opts := append(sfuConnectOptions(netproxy.Default()), lksdk.WithInterceptors([]interceptor.Factory{factory}), lksdk.WithIncludeDefaultInterceptors(true))
	opts = append(opts, options...)
	if err := c.room.JoinWithContextAndToken(ctx, endpoint, token, opts...); err != nil {
		return nil, err
	}
	return c, nil
}

func sfuConnectOptions(r *netproxy.Router) []lksdk.ConnectOption {
	opts := []lksdk.ConnectOption{
		lksdk.WithAutoSubscribe(true),
		lksdk.WithConnectTimeout(sfuConnectTimeout),
	}
	if r != nil && r.HasActiveProxy() {
		opts = append(opts, lksdk.WithICEProxyDialer(r.TCPDialer()))
	}
	return opts
}

func (c *sfuConn) identities() []string {
	var out []string
	for _, p := range c.room.GetRemoteParticipants() {
		out = append(out, p.Identity())
	}
	return out
}

func (c *sfuConn) close() { c.room.Disconnect() }

// readTrack feeds a remote track's packets to push until the track ends.
func readTrack(track *webrtc.TrackRemote, push func(*rtp.Packet)) {
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		push(pkt)
	}
}
