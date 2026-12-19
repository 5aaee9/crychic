// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"maps"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/interceptor"
	"github.com/pion/interceptor/pkg/stats"
	"github.com/pion/webrtc/v4"
	"maunium.net/go/mautrix/id"
)

func sfuHostFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if net.ParseIP(host) != nil {
		return ""
	}
	return host
}

type rtpGetters struct {
	mu      sync.RWMutex
	getters map[string]stats.Getter
}

func (g *rtpGetters) statsFactory() (interceptor.Factory, error) {
	f, err := stats.NewInterceptor()
	if err != nil {
		return nil, err
	}
	f.OnNewPeerConnection(g.addStatsGetter)
	return f, nil
}

func (g *rtpGetters) addStatsGetter(id string, getter stats.Getter) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.getters == nil {
		g.getters = make(map[string]stats.Getter)
	}
	g.getters[id] = getter
}
func (g *rtpGetters) rtpStats(ssrc uint32) *stats.Stats {
	g.mu.RLock()
	getters := slices.Collect(maps.Values(g.getters))
	g.mu.RUnlock()
	for _, getter := range getters {
		if s := getter.Get(ssrc); s != nil {
			return s
		}
	}
	return nil
}

type meshPeerRef struct {
	memberID string
	userID   id.UserID
	role     meshRole
	pc       *webrtc.PeerConnection
}

func (m *mesh) peerRefs() []meshPeerRef {
	m.statsMu.RLock()
	defer m.statsMu.RUnlock()
	return slices.Collect(maps.Values(m.statsPeers))
}

func candidateKind(t webrtc.ICECandidateType) ICECandidateKind {
	switch t {
	case webrtc.ICECandidateTypeHost:
		return ICECandidateHost
	case webrtc.ICECandidateTypeSrflx:
		return ICECandidateServerReflexive
	case webrtc.ICECandidateTypePrflx:
		return ICECandidatePeerReflexive
	case webrtc.ICECandidateTypeRelay:
		return ICECandidateRelay
	}
	return ICECandidateUnknown
}

type transportSample struct {
	rx, tx        uint64
	rtt           float64
	local, remote ICECandidateKind
	protocol      TransportProtocol
	dtls, srtp    string
	state         PeerTransportState
	sent          uint64
	// acked counts sent packets the receiver reported getting.
	acked        uint64
	hasFeedback  bool
	fractionLost float64
	feedbackRTT  float64
}

func parseWebRTCStats(report webrtc.StatsReport) transportSample {
	var out transportSample
	var pair webrtc.ICECandidatePairStats
	for _, v := range report {
		switch t := v.(type) {
		case webrtc.TransportStats:
			out.dtls, out.srtp = t.DTLSCipher, t.SRTPCipher
			out.rx, out.tx = t.BytesReceived, t.BytesSent
			if selected, ok := report[t.SelectedCandidatePairID].(webrtc.ICECandidatePairStats); ok {
				pair = selected
			}
		case webrtc.ICECandidatePairStats:
			if pair.ID == "" && t.Nominated {
				pair = t
			}
		}
	}
	if pair.ID != "" {
		out.rx, out.tx = pair.BytesReceived, pair.BytesSent
		if pair.CurrentRoundTripTime > 0 {
			out.rtt = pair.CurrentRoundTripTime * 1000
		}
		local, _ := report[pair.LocalCandidateID].(webrtc.ICECandidateStats)
		remote, _ := report[pair.RemoteCandidateID].(webrtc.ICECandidateStats)
		out.local, out.remote = candidateKind(local.CandidateType), candidateKind(remote.CandidateType)
		switch strings.ToLower(local.Protocol) {
		case "udp":
			out.protocol = TransportProtocolUDP
		case "tcp":
			out.protocol = TransportProtocolTCP
		}
	}
	return out
}

func inspectPC(pc *webrtc.PeerConnection, g *rtpGetters) transportSample {
	if pc == nil {
		return transportSample{}
	}
	t := parseWebRTCStats(pc.GetStats())
	switch pc.ConnectionState() {
	case webrtc.PeerConnectionStateConnected:
		t.state = PeerTransportConnected
	case webrtc.PeerConnectionStateNew, webrtc.PeerConnectionStateConnecting:
		t.state = PeerTransportConnecting
	case webrtc.PeerConnectionStateDisconnected:
		t.state = PeerTransportReconnecting
	case webrtc.PeerConnectionStateClosed:
		t.state = PeerTransportDisconnected
	case webrtc.PeerConnectionStateFailed:
		t.state = PeerTransportFailed
	}
	for _, sender := range pc.GetSenders() {
		// Video feedback must not mask a stalled microphone.
		if track := sender.Track(); track == nil || track.Kind() != webrtc.RTPCodecTypeAudio {
			continue
		}
		enc := sender.GetParameters().Encodings
		if len(enc) == 0 {
			continue
		}
		s := g.rtpStats(uint32(enc[0].SSRC))
		if s == nil {
			continue
		}
		outbound := s.OutboundRTPStreamStats
		feedback := s.RemoteInboundRTPStreamStats
		t.sent += uint64(outbound.PacketsSent)
		t.acked += feedback.PacketsReceived
		if t.tx == 0 {
			t.tx = uint64(outbound.BytesSent)
		}
		if feedback.PacketsReceived > 0 || feedback.PacketsLost > 0 || feedback.RoundTripTimeMeasurements > 0 {
			t.hasFeedback = true
			t.fractionLost = feedback.FractionLost
		}
		if feedback.RoundTripTime > 0 {
			t.feedbackRTT = float64(feedback.RoundTripTime) / float64(time.Millisecond)
		}
	}
	return t
}

func roomState(room *lksdk.Room) PeerTransportState {
	switch room.ConnectionState() {
	case lksdk.ConnectionStateConnected:
		return PeerTransportConnected
	case lksdk.ConnectionStateReconnecting:
		return PeerTransportReconnecting
	case lksdk.ConnectionStateDisconnected:
		return PeerTransportDisconnected
	}
	return PeerTransportConnecting
}
