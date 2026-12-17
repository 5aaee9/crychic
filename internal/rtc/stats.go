// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"cmp"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"crychic/internal/netproxy"
	"github.com/pion/webrtc/v4"
	"maunium.net/go/mautrix/id"
)

type CallTopology uint8

const (
	CallTopologyUnknown CallTopology = iota
	CallTopologySFU
	CallTopologyFullMesh
	CallTopologyHybrid
)

type CallEncryptionMode uint8

const (
	CallEncryptionNone CallEncryptionMode = iota
	CallEncryptionE2EE
	CallEncryptionDTLS
)

type ICECandidateKind uint8

const (
	ICECandidateUnknown ICECandidateKind = iota
	ICECandidateHost
	ICECandidateServerReflexive
	ICECandidatePeerReflexive
	ICECandidateRelay
)

type TransportProtocol uint8

const (
	TransportProtocolUnknown TransportProtocol = iota
	TransportProtocolUDP
	TransportProtocolTCP
)

type PeerTransportState uint8

const (
	PeerTransportUnknown PeerTransportState = iota
	PeerTransportConnecting
	PeerTransportConnected
	PeerTransportReconnecting
	PeerTransportDisconnected
	PeerTransportFailed
)

type CallNetworkStats struct {
	HasRTT                                                                               bool
	RTTMs, AvgRTTMs, MaxRTTMs                                                            float64
	HasJitter                                                                            bool
	JitterMs                                                                             float64
	HasRxLoss                                                                            bool
	RxLossPct                                                                            float64
	HasTxLoss                                                                            bool
	TxLossPct                                                                            float64
	RxBitrateBps, TxBitrateBps                                                           float64
	RxBytes, TxBytes                                                                     uint64
	RTTHistoryMs, RxBitrateHistory, TxBitrateHistory, RxLossHistoryPct, TxLossHistoryPct []float64
}

type CallConnectionStats struct {
	Topology                        CallTopology
	Encryption                      CallEncryptionMode
	LocalKeyIndex                   int
	ProxyActive, RelayOnly          bool
	Protocol                        TransportProtocol
	LocalCandidate, RemoteCandidate ICECandidateKind
	DTLSCipher, SRTPCipher          string
	SFUs                            []SFUConnStats
}

type SFUConnStats struct {
	Host, Region                    string
	Publishing                      bool
	State                           PeerTransportState
	HasRTT                          bool
	RTTMs                           float64
	Protocol                        TransportProtocol
	LocalCandidate, RemoteCandidate ICECandidateKind
	RemoteStreams                   int
}

type CallAudioStats struct {
	Backend                                                             string
	SampleRate, Channels, FrameMs                                       int
	Codec                                                               string
	TargetBitrateBps                                                    int
	FECEnabled, DTXEnabled                                              bool
	EchoCancellation, NoiseSuppression, AutoGainControl                 bool
	InputDevice, OutputDevice                                           string
	LatencyMs                                                           float64
	CaptureFrames, RenderFrames, CaptureDrops, RenderUnderruns          int64
	FECRecoveredFrames, PLCConcealedFrames, JitterResets, DecryptErrors uint64
}

type CallPeerStreamStats struct {
	MemberID                                                  string
	UserID                                                    id.UserID
	Identity                                                  string
	ViaMesh                                                   bool
	SFUHost                                                   string
	State                                                     PeerTransportState
	Protocol                                                  TransportProtocol
	LocalCandidate, RemoteCandidate                           ICECandidateKind
	RxBitrateBps                                              float64
	HasLoss                                                   bool
	RxLossPct                                                 float64
	HasJitter                                                 bool
	JitterMs                                                  float64
	HasRTT                                                    bool
	RTTMs, JitterBufferMs                                     float64
	PacketsReceived, FECRecovered, PLCConcealed, JitterResets uint64
	Encrypted, HasKey                                         bool
	KeyIndex                                                  int
	DecryptOK                                                 bool
	DecryptErrors                                             uint64
	AudioLevel                                                float32
}

type CallStats struct {
	Active     bool
	SampledAt  time.Time
	Network    CallNetworkStats
	Connection CallConnectionStats
	Audio      CallAudioStats
	Peers      []CallPeerStreamStats
}

func (c *Controller) Stats() CallStats {
	k := c.current()
	if k == nil {
		return CallStats{}
	}
	latest := k.stats.latest.Load()
	if latest == nil {
		return CallStats{Active: true, Connection: CallConnectionStats{LocalKeyIndex: -1}}
	}
	out := *latest
	out.Connection.SFUs = slices.Clone(out.Connection.SFUs)
	out.Peers = slices.Clone(out.Peers)
	n := &out.Network
	n.RTTHistoryMs = slices.Clone(n.RTTHistoryMs)
	n.RxBitrateHistory = slices.Clone(n.RxBitrateHistory)
	n.TxBitrateHistory = slices.Clone(n.TxBitrateHistory)
	n.RxLossHistoryPct = slices.Clone(n.RxLossHistoryPct)
	n.TxLossHistoryPct = slices.Clone(n.TxLossHistoryPct)
	return out
}

type history struct {
	values      [60]float64
	next, count int
}

func (h *history) add(v float64) {
	h.values[h.next] = v
	h.next = (h.next + 1) % len(h.values)
	h.count = min(h.count+1, len(h.values))
}

func (h *history) ordered() []float64 {
	out := make([]float64, h.count)
	n := copy(out, h.values[h.next:h.count])
	copy(out[n:], h.values[:h.next])
	return out
}

func (h *history) avgMax() (avg, peak float64) {
	valid := 0
	for _, v := range h.values[:h.count] {
		if v > 0 {
			avg += v
			peak = max(peak, v)
			valid++
		}
	}
	if valid > 0 {
		avg /= float64(valid)
	}
	return
}

func bitrate(before, after uint64, dt time.Duration) float64 {
	if dt <= 0 || after < before {
		return 0
	}
	return float64(after-before) * 8 / dt.Seconds()
}

type reception struct {
	received uint64
	lost     int64
}

func (r reception) delta(prev reception) reception {
	if r.received < prev.received || r.lost < prev.lost {
		return reception{}
	}
	return reception{r.received - prev.received, r.lost - prev.lost}
}
func (r reception) loss() (float64, bool) {
	total := float64(r.received) + float64(r.lost)
	if total <= 0 {
		return 0, false
	}
	return 100 * float64(r.lost) / total, true
}

type streamCounters struct {
	bytes   uint64
	packets reception
	ssrc    uint32
}

type callStatsCollector struct {
	latest                      atomic.Pointer[CallStats]
	rtt, rx, tx, rxLoss, txLoss history
	streams                     map[*remoteStream]streamCounters
	transports                  map[*webrtc.PeerConnection]transportSample
	health                      healthTracker
}

func (c *callStatsCollector) record(s *CallStats) {
	n := &s.Network
	c.rtt.add(n.RTTMs)
	c.rx.add(n.RxBitrateBps)
	c.tx.add(n.TxBitrateBps)
	c.rxLoss.add(n.RxLossPct)
	c.txLoss.add(n.TxLossPct)
	n.AvgRTTMs, n.MaxRTTMs = c.rtt.avgMax()
	n.RTTHistoryMs = c.rtt.ordered()
	n.RxBitrateHistory = c.rx.ordered()
	n.TxBitrateHistory = c.tx.ordered()
	n.RxLossHistoryPct = c.rxLoss.ordered()
	n.TxLossHistoryPct = c.txLoss.ordered()
	c.latest.Store(s)
}

func (k *call) statsLoop() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for k.ctx.Err() == nil {
		k.sampleStats(time.Now())
		select {
		case <-k.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (k *call) audioSnapshot() (CallAudioStats, *engine, *mesh) {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	a := CallAudioStats{FrameMs: int(frameDuration.Milliseconds()), Codec: "Opus", TargetBitrateBps: 32000, FECEnabled: true, DTXEnabled: true, InputDevice: k.audioPrefs.InputDevice, OutputDevice: k.audioPrefs.OutputDevice}
	if k.voice != nil {
		f, v := k.voice.Format(), k.voice.Stats()
		a.Backend, a.SampleRate, a.Channels = string(f.Backend), f.SampleRate, f.Channels
		a.EchoCancellation, a.NoiseSuppression, a.AutoGainControl = f.Processing.EchoCancellation, f.Processing.NoiseSuppression, f.Processing.AutoGainControl
		a.CaptureFrames, a.RenderFrames = int64(v.CaptureFrames), int64(v.RenderFrames)
		a.CaptureDrops, a.RenderUnderruns = int64(v.CaptureDrops), int64(v.RenderUnderruns)
		a.LatencyMs = float64(v.Latency) / float64(time.Millisecond)
	}
	return a, k.eng, k.mesh
}

func (k *call) sampleStats(now time.Time) {
	a, eng, m := k.audioSnapshot()
	if eng == nil {
		return
	}
	k.mu.Lock()
	conns := slices.Collect(maps.Values(k.conns))
	pub, members := k.publish, maps.Clone(k.members)
	k.mu.Unlock()
	slices.SortFunc(conns, func(a, b *sfuConn) int {
		if (a == pub) != (b == pub) {
			if a == pub {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.host, b.host)
	})
	s := &CallStats{Active: true, SampledAt: now, Audio: a}
	c, n := &s.Connection, &s.Network
	c.LocalKeyIndex = -1
	hasSFU := k.session.HasSFU() || len(conns) > 0
	if hasSFU {
		c.Topology = CallTopologySFU
	}
	if m != nil {
		c.RelayOnly = m.relayOnly
		c.Topology = CallTopologyFullMesh
		if hasSFU {
			c.Topology = CallTopologyHybrid
		}
	}
	switch {
	case k.encrypted && hasSFU:
		c.Encryption = CallEncryptionE2EE
		c.LocalKeyIndex = int(k.own.CurrentKeyIndex())
	case m != nil && !hasSFU:
		c.Encryption = CallEncryptionDTLS
	default:
		c.Encryption = CallEncryptionNone
	}
	if router := netproxy.Default(); router != nil {
		c.ProxyActive = router.HasActiveProxy()
	}
	collector := &k.stats
	var dt time.Duration
	if last := collector.latest.Load(); last != nil {
		dt = now.Sub(last.SampledAt)
	}
	transports := make(map[*webrtc.PeerConnection]transportSample)
	var sent, lossSum, rttSum, rttCount, feedbackRTT float64
	inspect := func(pc *webrtc.PeerConnection, g *rtpGetters) transportSample {
		if pc == nil {
			return transportSample{}
		}
		if t, ok := transports[pc]; ok {
			return t
		}
		t := inspectPC(pc, g)
		transports[pc] = t
		n.RxBytes += t.rx
		n.TxBytes += t.tx
		if prev, ok := collector.transports[pc]; ok {
			n.RxBitrateBps += bitrate(prev.rx, t.rx, dt)
			n.TxBitrateBps += bitrate(prev.tx, t.tx, dt)
			if t.hasFeedback && t.sent > prev.sent {
				packets := float64(t.sent - prev.sent)
				sent += packets
				lossSum += packets * t.fractionLost
			}
		}
		if t.rtt > 0 {
			rttSum += t.rtt
			rttCount++
		}
		feedbackRTT = max(feedbackRTT, t.feedbackRTT)
		if c.Protocol == TransportProtocolUnknown {
			c.Protocol, c.LocalCandidate, c.RemoteCandidate = t.protocol, t.local, t.remote
			c.DTLSCipher, c.SRTPCipher = t.dtls, t.srtp
		}
		return t
	}
	var ownSent, ownAcked uint64
	subscribers := make(map[*sfuConn]transportSample)
	indices := make(map[*sfuConn]int)
	for _, conn := range conns {
		if conn.room == nil {
			continue
		}
		var publisher, sub transportSample
		if local := conn.room.LocalParticipant; local != nil {
			publisher = inspect(local.GetPublisherPeerConnection(), &conn.rtpGetters)
			sub = inspect(local.GetSubscriberPeerConnection(), &conn.rtpGetters)
		}
		subscribers[conn] = sub
		if conn == pub {
			ownSent, ownAcked = ownSent+publisher.sent, ownAcked+publisher.acked
		}
		t := sub
		if conn == pub && publisher.protocol != TransportProtocolUnknown {
			t = publisher
		}
		if t.rtt == 0 {
			t.rtt = publisher.feedbackRTT
		}
		indices[conn] = len(c.SFUs)
		c.SFUs = append(c.SFUs, SFUConnStats{
			Host:            conn.host,
			Region:          conn.room.ServerInfo().GetRegion(),
			Publishing:      conn == pub,
			State:           roomState(conn.room),
			HasRTT:          t.rtt > 0,
			RTTMs:           t.rtt,
			Protocol:        t.protocol,
			LocalCandidate:  t.local,
			RemoteCandidate: t.remote,
		})
	}
	meshSubs := make(map[string]transportSample)
	if m != nil {
		for _, ref := range m.peerRefs() {
			t := inspect(ref.pc, m.rtpGetters)
			switch ref.role {
			case meshSubscriber:
				meshSubs[meshIdentity(ref.memberID)] = t
			case meshPublisher:
				ownSent, ownAcked = ownSent+t.sent, ownAcked+t.acked
			}
		}
	}
	collector.transports = transports
	if rttCount > 0 {
		n.RTTMs = rttSum / rttCount
	} else {
		n.RTTMs = feedbackRTT
	}
	n.HasRTT = n.RTTMs > 0
	if sent > 0 {
		n.HasTxLoss = true
		n.TxLossPct = 100 * lossSum / sent
	}
	var aggregate reception
	streams := make(map[*remoteStream]streamCounters)
	var healthStreams []streamHealthInput
	for _, snap := range eng.streamSnapshots() {
		p, stream := snap.peer, snap.stream
		member := members[p.Identity]
		p.MemberID, p.UserID = member.MemberID, member.UserID
		if stream.ring != nil {
			p.HasKey, p.KeyIndex = stream.ring.hasAny(), stream.ring.lastKeyIndex()
		}
		var getter *rtpGetters
		var t transportSample
		if conn := stream.conn; conn != nil {
			p.SFUHost = conn.host
			getter = &conn.rtpGetters
			t = subscribers[conn]
			if i, ok := indices[conn]; ok {
				c.SFUs[i].RemoteStreams++
			}
		} else if m != nil {
			p.ViaMesh = true
			p.Encrypted = true
			p.DecryptOK = true
			p.KeyIndex = -1
			t = meshSubs[p.Identity]
			getter = m.rtpGetters
		}
		p.State, p.Protocol, p.LocalCandidate, p.RemoteCandidate = t.state, t.protocol, t.local, t.remote
		p.HasRTT, p.RTTMs = t.rtt > 0, t.rtt
		cur := streamCounters{bytes: snap.bytes, ssrc: snap.ssrc}
		prev, known := collector.streams[stream]
		if known && prev.ssrc == cur.ssrc {
			p.RxBitrateBps = bitrate(prev.bytes, cur.bytes, dt)
		}
		if getter != nil && snap.ssrc != 0 {
			if stats := getter.rtpStats(snap.ssrc); stats != nil {
				in := stats.InboundRTPStreamStats
				p.HasJitter, p.JitterMs = true, float64(in.Jitter)*1000
				n.HasJitter, n.JitterMs = true, max(n.JitterMs, p.JitterMs)
				cur.packets = reception{uint64(in.PacketsReceived), int64(in.PacketsLost)}
				if known && prev.ssrc == cur.ssrc {
					delta := cur.packets.delta(prev.packets)
					p.RxLossPct, p.HasLoss = delta.loss()
					aggregate.received += delta.received
					aggregate.lost += delta.lost
				}
			}
		}
		streams[stream] = cur
		s.Audio.FECRecoveredFrames += p.FECRecovered
		s.Audio.PLCConcealedFrames += p.PLCConcealed
		s.Audio.JitterResets += p.JitterResets
		s.Audio.DecryptErrors += p.DecryptErrors
		s.Peers = append(s.Peers, p)
		healthStreams = append(healthStreams, streamHealthInput{stream: stream, peer: p})
	}
	collector.streams = streams
	k.recordHealth(now, members, healthStreams, pub != nil || m != nil, ownSent, ownAcked)
	n.RxLossPct, n.HasRxLoss = aggregate.loss()
	slices.SortFunc(s.Peers, func(a, b CallPeerStreamStats) int {
		return cmp.Or(cmp.Compare(a.MemberID, b.MemberID), cmp.Compare(a.Identity, b.Identity))
	})
	collector.record(s)
}
