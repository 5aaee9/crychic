// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"crychic/internal/mediacodec/opus"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
)

func TestStatsHistory(t *testing.T) {
	var h history
	if len(h.ordered()) != 0 {
		t.Fatal("nonempty history")
	}
	h.add(10)
	h.add(0)
	h.add(20)
	if avg, peak := h.avgMax(); avg != 15 || peak != 20 || !slices.Equal(h.ordered(), []float64{10, 0, 20}) {
		t.Fatal(avg, peak, h.ordered())
	}
	for i := 1; i <= 65; i++ {
		h.add(float64(i))
	}
	got := h.ordered()
	if len(got) != 60 {
		t.Fatal(len(got))
	}
	for i, v := range got {
		if v != float64(6+i) {
			t.Fatal(got)
		}
	}
	if avg, peak := h.avgMax(); avg != 35.5 || peak != 65 {
		t.Fatal(avg, peak)
	}
}

func TestStatsIntervals(t *testing.T) {
	if bitrate(100, 200, 2*time.Second) != 400 || bitrate(200, 100, time.Second) != 0 || bitrate(1, 2, 0) != 0 {
		t.Fatal("bad interval rate")
	}
	before := reception{100, 10}
	if pct, ok := (reception{109, 11}).delta(before).loss(); !ok || pct != 10 {
		t.Fatal(pct, ok)
	}
	for _, after := range []reception{before, {1, 0}, {110, 9}} {
		if _, ok := after.delta(before).loss(); ok {
			t.Fatal(after)
		}
	}
}

func TestStatsTransportPrivacy(t *testing.T) {
	for _, tc := range []struct {
		local, remote         webrtc.ICECandidateType
		protocol              string
		wantLocal, wantRemote ICECandidateKind
		wantProtocol          TransportProtocol
	}{
		{webrtc.ICECandidateTypeHost, webrtc.ICECandidateTypeSrflx, "udp", ICECandidateHost, ICECandidateServerReflexive, TransportProtocolUDP},
		{webrtc.ICECandidateTypeRelay, webrtc.ICECandidateTypePrflx, "tcp", ICECandidateRelay, ICECandidatePeerReflexive, TransportProtocolTCP},
	} {
		report := webrtc.StatsReport{
			"transport": webrtc.TransportStats{SelectedCandidatePairID: "selected", DTLSCipher: "dtls", SRTPCipher: "srtp"},
			"selected":  webrtc.ICECandidatePairStats{ID: "selected", LocalCandidateID: "l", RemoteCandidateID: "r", BytesReceived: 42, BytesSent: 72, CurrentRoundTripTime: .025},
			"l":         webrtc.ICECandidateStats{IP: "192.0.2.1", Port: 45678, Protocol: tc.protocol, CandidateType: tc.local},
			"r":         webrtc.ICECandidateStats{IP: "192.0.2.2", Port: 45679, CandidateType: tc.remote},
		}
		got := parseWebRTCStats(report)
		if got.local != tc.wantLocal || got.remote != tc.wantRemote || got.protocol != tc.wantProtocol || got.rtt != 25 || got.rx != 42 || got.tx != 72 || got.dtls != "dtls" || got.srtp != "srtp" {
			t.Fatal(got)
		}
		if raw := fmt.Sprintf("%+v", got); strings.Contains(raw, "192.0.2") || strings.Contains(raw, "4567") {
			t.Fatal("candidate address leaked")
		}
		delete(report, "transport")
		pair := report["selected"].(webrtc.ICECandidatePairStats)
		pair.Nominated = true
		report["selected"] = pair
		if parseWebRTCStats(report).rtt != 25 {
			t.Fatal("missing nominated pair")
		}
	}
	if sfuHostFromURL("wss://user:pass@sfu.example.org:443/rtc?token=test#frag") != "sfu.example.org" || sfuHostFromURL("wss://192.0.2.10:7880/rtc") != "" || sfuHostFromURL("") != "" || sfuHostFromURL("%zz") != "" {
		t.Fatal("invalid host extraction")
	}
}

type statsDecryptor struct{}

func (statsDecryptor) DecryptFrame(p []byte) ([]byte, error) {
	if len(p) == 0 {
		return nil, errors.New("bad frame")
	}
	return p, nil
}

func TestStreamTelemetry(t *testing.T) {
	var ring keyRing
	if ring.lastKeyIndex() != -1 {
		t.Fatal("unused ring")
	}
	if err := ring.set(255, newMediaKey(32)); err != nil {
		t.Fatal(err)
	}
	_, _ = ring.GetKey(255)
	_, _ = ring.GetKey(0)
	if ring.lastKeyIndex() != 255 {
		t.Fatal(ring.lastKeyIndex())
	}
	s, err := newRemoteStream("peer", statsDecryptor{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, seq := range []uint16{1, 2, 3, 5, 6, 7} {
		data := []byte{0xf8, 0xff, 0xfe}
		if seq == 1 {
			data = nil
		}
		s.push(&rtp.Packet{Header: rtp.Header{SSRC: 99, SequenceNumber: seq}, Payload: data})
	}
	mix := make([]float32, opus.FrameSize)
	s.next(mix)
	first := s.statsSnapshot()
	if first.ssrc != 99 || first.bytes != 15 || first.peer.PacketsReceived != 6 || first.peer.DecryptErrors != 1 || first.peer.JitterBufferMs != 100 || first.peer.PLCConcealed != 1 {
		t.Fatal(first)
	}
	for range 6 + jitterGiveUp {
		s.next(mix)
	}
	p := s.statsSnapshot().peer
	if !p.DecryptOK || p.FECRecovered != 1 || p.PLCConcealed < 2 || p.JitterResets != 1 || p.JitterBufferMs != 0 {
		t.Fatal(p)
	}
}

func TestControllerStatsIsolation(t *testing.T) {
	var c Controller
	if c.Stats().Active {
		t.Fatal("idle")
	}
	c.call = &call{}
	c.call.stats.record(&CallStats{Active: true, Peers: []CallPeerStreamStats{{Identity: "peer"}}, Connection: CallConnectionStats{SFUs: []SFUConnStats{{Host: "example.org"}}}})
	for range 4 {
		t.Run("reader", func(t *testing.T) {
			t.Parallel()
			s := c.Stats()
			if !s.Active || s.Peers[0].Identity != "peer" || s.Connection.SFUs[0].Host != "example.org" {
				t.Fatal(s)
			}
			s.Peers[0].Identity = ""
			s.Connection.SFUs[0].Host = ""
			n := s.Network
			for _, values := range [][]float64{n.RTTHistoryMs, n.RxBitrateHistory, n.TxBitrateHistory, n.RxLossHistoryPct, n.TxLossHistoryPct} {
				if values[0] != 0 {
					t.Fatal(values)
				}
				values[0] = 1
			}
		})
	}
}
