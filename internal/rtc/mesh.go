// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"

	"github.com/livekit/protocol/logger/pionlogger"
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"

	"crychic/internal/matrix"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/netproxy"
)

const (
	// meshMaxPeers bounds the connections in each direction; MSC4575 lets clients refuse more.
	meshMaxPeers = 16
	// meshCandidateBatch collects trickled candidates into one message.
	meshCandidateBatch = 200 * time.Millisecond
	// meshOfferTimeout and meshConnectTimeout end a subscription that never comes up.
	meshOfferTimeout   = 20 * time.Second
	meshConnectTimeout = 30 * time.Second
	meshRetryMin       = 2 * time.Second
	meshRetryMax       = time.Minute
	meshSendTimeout    = 10 * time.Second
	meshSendRetry      = time.Second
	// meshTurnRetry is how long a failed TURN lookup is remembered.
	meshTurnRetry = time.Minute
	meshQueueMax  = 4096
)

// meshStreamPrefix marks the identities of streams that arrive over full mesh.
const meshStreamPrefix = "mesh:"

func meshIdentity(memberID string) string { return meshStreamPrefix + memberID }

// meshSignaler is what a mesh needs from the Matrix side of the call.
type meshSignaler interface {
	// members returns the call's joined members as they are now.
	members() []matrix.CallMember
	peerFor(ctx context.Context, memberID string) (matrix.MeshPeer, error)
	send(ctx context.Context, peer matrix.MeshPeer, kind rtcwire.MeshKind, msg rtcwire.MeshMessage) error
	turn(ctx context.Context) (*mautrix.RespTurnServer, error)
}

type meshRole uint8

const (
	meshPublisher meshRole = iota + 1
	meshSubscriber
)

func (r meshRole) String() string {
	if r == meshPublisher {
		return "publisher"
	}
	return "subscriber"
}

// meshConn is one MSC4575 connection, which this device either publishes or subscribes on.
type meshConn struct {
	role   meshRole
	peer   matrix.MeshPeer
	id     string
	pc     *webrtc.PeerConnection
	ctl    *webrtc.DataChannel
	closed bool
	// switched is set once signalling moved to the control channel.
	switched   bool
	ctlOpen    bool
	remoteSet  bool
	remoteCand []webrtc.ICECandidateInit
	localCand  []rtcwire.ICECandidate
	candTimer  *time.Timer
	timer      *time.Timer

	// Publisher side.
	offerOut         bool
	sender           *webrtc.RTPSender
	mid              string
	inUse            bool
	screenAudio      *webrtc.RTPTransceiver
	screenAudioInUse bool

	video       [2]*webrtc.RTPTransceiver
	remoteVideo map[string]*webrtc.TrackRemote
	// Subscriber side.
	tracks  rtcwire.TrackMetadata
	playing map[string]bool
	up      bool
}

// mesh runs this device's MSC4575 full mesh connections: it publishes the
// microphone to members that subscribe, and subscribes to the members it wants.
type mesh struct {
	video         [2]meshVideo
	onVideo       func(*videoFeed, func())
	muteVideo     func(*webrtc.TrackRemote, bool)
	onScreenAudio func(identity string, track *webrtc.TrackRemote)
	*rtpGetters
	statsMu     sync.RWMutex
	statsPeers  map[*webrtc.PeerConnection]meshPeerRef
	log         *zerolog.Logger
	sig         meshSignaler
	self        string
	api         *webrtc.API
	track       *webrtc.TrackLocalStaticSample
	screenAudio *webrtc.TrackLocalStaticSample
	// want reports whether to receive a member over full mesh.
	want      func(matrix.CallMember) bool
	onTrack   func(identity string, track *webrtc.TrackRemote)
	onGone    func(identity string)
	relayOnly bool
	onActive  func(bool)

	ctx     context.Context
	cancel  context.CancelFunc
	stopped chan struct{}

	qmu   sync.Mutex
	queue []func()
	wake  chan struct{}

	// Owned by the worker goroutine.
	muted             bool
	screenAudioActive bool
	pubs              map[string]*meshConn
	subs              map[string]*meshConn
	peers             map[string]matrix.MeshPeer
	resolving         map[string]bool
	retry             map[string]int
	notBefore         map[string]time.Time
	outSeq            map[string]int64
	inbox             map[string]*meshInbox
	ice               []webrtc.ICEServer
	iceUntil          time.Time
	iceFetching       bool
	active            bool
}

type meshOptions struct {
	onVideo       func(*videoFeed, func())
	muteVideo     func(*webrtc.TrackRemote, bool)
	onScreenAudio func(identity string, track *webrtc.TrackRemote)
	settings      func(*webrtc.SettingEngine)
	relayOnly     bool
	initialTurn   *mautrix.RespTurnServer
	onActive      func(bool)
}

func newMesh(parent context.Context, log *zerolog.Logger, sig meshSignaler, self string, want func(matrix.CallMember) bool,
	onTrack func(string, *webrtc.TrackRemote), onGone func(string), opts meshOptions) (*mesh, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: opusCapability, PayloadType: 111}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, err
	}
	for i, ok := range decodableVideo() {
		if !ok {
			continue
		}
		f := videoFormats[i]
		if err := me.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: f.capability, PayloadType: f.payload}, webrtc.RTPCodecTypeVideo); err != nil {
			return nil, err
		}
	}
	reg := &interceptor.Registry{}
	getters := new(rtpGetters)
	factory, err := getters.statsFactory()
	if err != nil {
		return nil, err
	}
	reg.Add(factory)
	if err := webrtc.RegisterDefaultInterceptors(me, reg); err != nil {
		return nil, err
	}
	se := webrtc.SettingEngine{LoggerFactory: pionlogger.NewLoggerFactory(lkLogger{l: *log, scope: "pion"})}
	if r := netproxy.Default(); r != nil && r.HasActiveProxy() {
		se.SetICEProxyDialer(r.TCPDialer())
	}
	if opts.settings != nil {
		opts.settings(&se)
	}
	track, err := webrtc.NewTrackLocalStaticSample(opusCapability, "microphone", "crychic")
	if err != nil {
		return nil, err
	}
	screenAudio, err := webrtc.NewTrackLocalStaticSample(opusCapability, "screen-audio", "crychic-screen")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	m := &mesh{
		rtpGetters: getters, statsPeers: make(map[*webrtc.PeerConnection]meshPeerRef),
		log: log, sig: sig, self: self, want: want, onTrack: onTrack, onGone: onGone,
		relayOnly: opts.relayOnly, onActive: opts.onActive,
		api:         webrtc.NewAPI(webrtc.WithMediaEngine(me), webrtc.WithSettingEngine(se), webrtc.WithInterceptorRegistry(reg)),
		track:       track,
		screenAudio: screenAudio,
		ctx:         ctx, cancel: cancel, stopped: make(chan struct{}), wake: make(chan struct{}, 1),
		pubs: map[string]*meshConn{}, subs: map[string]*meshConn{}, peers: map[string]matrix.MeshPeer{},
		resolving: map[string]bool{}, retry: map[string]int{}, notBefore: map[string]time.Time{},
		outSeq: map[string]int64{}, inbox: map[string]*meshInbox{},
	}
	if opts.initialTurn != nil {
		m.setTurn(opts.initialTurn, nil)
	}
	m.onVideo, m.muteVideo, m.onScreenAudio = opts.onVideo, opts.muteVideo, opts.onScreenAudio
	if err := m.initVideo(); err != nil {
		cancel()
		return nil, err
	}
	go m.run()
	if opts.initialTurn == nil {
		// Fetch TURN credentials before the first connection needs them.
		m.do(func() { m.iceServers() })
	}
	return m, nil
}

// do runs fn on the worker goroutine; it never blocks.
func (m *mesh) do(fn func()) {
	m.qmu.Lock()
	if len(m.queue) >= meshQueueMax {
		m.qmu.Unlock()
		m.log.Warn().Msg("Full mesh work queue is full, dropping work")
		return
	}
	m.queue = append(m.queue, fn)
	m.qmu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *mesh) run() {
	defer close(m.stopped)
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		}
		for {
			m.qmu.Lock()
			q := m.queue
			m.queue = nil
			m.qmu.Unlock()
			if len(q) == 0 {
				break
			}
			for _, fn := range q {
				if m.ctx.Err() != nil {
					return
				}
				fn()
			}
		}
	}
}

// write sends one encoded microphone frame to every subscriber.
func (m *mesh) write(pkt []byte) {
	_ = m.track.WriteSample(media.Sample{Data: pkt, Duration: frameDuration})
}

// writeScreenAudio sends one encoded screen-share audio frame to every subscriber.
func (m *mesh) writeScreenAudio(pkt []byte) {
	_ = m.screenAudio.WriteSample(media.Sample{Data: pkt, Duration: frameDuration})
}

// setScreenAudio announces whether shared system audio is active.
func (m *mesh) setScreenAudio(active bool) {
	m.do(func() {
		m.screenAudioActive = active
		for _, c := range m.pubs {
			if c.switched {
				m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlTrackMetadata, TrackMetadata: m.trackMetadata(c)})
			}
		}
	})
}

// signal takes a to-device message that the Matrix side authenticated.
func (m *mesh) signal(sig matrix.MeshSignal) {
	m.do(func() {
		from := sig.Msg.MemberID
		in := m.inbox[from]
		if in == nil {
			in = &meshInbox{}
			m.inbox[from] = in
		}
		now := time.Now()
		for _, s := range in.add(sig, now) {
			m.handle(s)
		}
		if in.waiting() {
			time.AfterFunc(meshGapTimeout, func() {
				m.do(func() {
					for _, s := range in.expire(time.Now()) {
						m.handle(s)
					}
				})
			})
		}
	})
}

// setMuted announces the microphone's mute state to subscribers.
func (m *mesh) setMuted(muted bool) {
	m.do(func() {
		m.muted = muted
		for _, c := range m.pubs {
			if c.switched {
				m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlTrackMetadata, TrackMetadata: m.trackMetadata(c)})
			}
		}
	})
}

// sync follows the call's members: it subscribes to those it wants and drops
// connections with members who left.
func (m *mesh) sync() {
	m.do(m.syncNow)
}

func (m *mesh) syncNow() {
	members := m.sig.members()
	joined := map[string]matrix.CallMember{}
	for _, cm := range members {
		if cm.MemberID != m.self {
			joined[cm.MemberID] = cm
		}
	}
	for id, c := range m.pubs {
		if _, ok := joined[id]; !ok {
			m.close(c, true, "member left")
		}
	}
	for id, c := range m.subs {
		if cm, ok := joined[id]; !ok || !m.want(cm) {
			m.close(c, true, "member left")
		}
	}
	for _, known := range []map[string]bool{keys(m.inbox), keys(m.peers), keys(m.retry), keys(m.notBefore)} {
		for id := range known {
			if _, ok := joined[id]; !ok {
				delete(m.inbox, id)
				delete(m.peers, id)
				delete(m.retry, id)
				delete(m.notBefore, id)
			}
		}
	}
	now := time.Now()
	for id, cm := range joined {
		if !m.want(cm) || m.subs[id] != nil || m.resolving[id] || now.Before(m.notBefore[id]) {
			continue
		}
		if len(m.subs) >= meshMaxPeers {
			m.log.Warn().Int("limit", meshMaxPeers).Msg("Not receiving more members over full mesh")
			break
		}
		if peer, ok := m.peers[id]; ok {
			m.subscribe(peer)
			continue
		}
		m.resolving[id] = true
		go func() {
			ctx, cancel := context.WithTimeout(m.ctx, meshSendTimeout)
			peer, err := m.sig.peerFor(ctx, id)
			cancel()
			m.do(func() {
				delete(m.resolving, id)
				if err != nil {
					m.backoff(id)
					return
				}
				m.peers[id] = peer
				m.syncNow()
			})
		}()
	}
}

func keys[V any](mp map[string]V) map[string]bool {
	out := make(map[string]bool, len(mp))
	for k := range mp {
		out[k] = true
	}
	return out
}

func (m *mesh) backoff(memberID string) {
	n := m.retry[memberID]
	m.retry[memberID] = n + 1
	wait := min(meshRetryMin<<min(n, 10), meshRetryMax)
	m.notBefore[memberID] = time.Now().Add(wait)
	time.AfterFunc(wait, m.sync)
}

func newConnectionID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	for i, v := range b {
		b[i] = alphabet[int(v)%len(alphabet)]
	}
	return string(b)
}

func (m *mesh) reportActive() {
	active := len(m.pubs) > 0 || len(m.subs) > 0
	if active == m.active {
		return
	}
	m.active = active
	if m.onActive != nil {
		m.onActive(active)
	}
}

func (m *mesh) subscribe(peer matrix.MeshPeer) {
	c := &meshConn{role: meshSubscriber, peer: peer, id: newConnectionID(), playing: map[string]bool{}}
	m.subs[peer.MemberID] = c
	m.reportActive()
	m.log.Info().Stringer("user_id", peer.UserID).Str("member_id", peer.MemberID).Msg("Subscribing to a call member over full mesh")
	m.sendSignal(c, rtcwire.MeshSubscribe, rtcwire.MeshMessage{})
	m.deadline(c, meshOfferTimeout, "no offer")
}

// deadline fails c unless its connection is up within d.
func (m *mesh) deadline(c *meshConn, d time.Duration, reason string) {
	if c.timer != nil {
		c.timer.Stop()
	}
	c.timer = time.AfterFunc(d, func() {
		m.do(func() {
			if !c.closed && !c.up {
				m.fail(c, reason)
			}
		})
	})
}

// fail closes a broken connection; a subscriber tries again later.
func (m *mesh) fail(c *meshConn, reason string) {
	m.log.Warn().Str("member_id", c.peer.MemberID).Stringer("role", c.role).Str("reason", reason).Msg("Full mesh connection failed")
	m.close(c, true, reason)
	if c.role == meshSubscriber {
		m.backoff(c.peer.MemberID)
	}
}

// close ends c, telling the other side when notify is set.
func (m *mesh) close(c *meshConn, notify bool, reason string) {
	if c.closed {
		return
	}
	c.closed = true
	if c.timer != nil {
		c.timer.Stop()
	}
	if c.candTimer != nil {
		c.candTimer.Stop()
	}
	switch c.role {
	case meshPublisher:
		if m.pubs[c.peer.MemberID] == c {
			delete(m.pubs, c.peer.MemberID)
		}
	case meshSubscriber:
		if m.subs[c.peer.MemberID] == c {
			delete(m.subs, c.peer.MemberID)
		}
		if len(c.playing) > 0 && m.onGone != nil {
			m.onGone(meshIdentity(c.peer.MemberID))
		}
	}
	m.reportActive()
	if notify {
		m.sendSignal(c, rtcwire.MeshClose, rtcwire.MeshMessage{Reason: reason})
	}
	if c.pc != nil {
		pc := c.pc
		m.statsMu.Lock()
		delete(m.statsPeers, pc)
		m.statsMu.Unlock()
		go func() { _ = pc.Close() }()
	}
}

// shutdown closes every connection, telling each peer, and waits up to limit for the messages.
func (m *mesh) shutdown(limit time.Duration) {
	done := make(chan []func(), 1)
	m.do(func() {
		var sends []func()
		for _, c := range m.pubs {
			sends = append(sends, m.closeLater(c))
		}
		for _, c := range m.subs {
			sends = append(sends, m.closeLater(c))
		}
		done <- sends
	})
	var sends []func()
	select {
	case sends = <-done:
	case <-m.stopped:
	case <-time.After(limit):
	}
	m.cancel()
	var wg sync.WaitGroup
	for _, send := range sends {
		wg.Go(send)
	}
	waited := make(chan struct{})
	go func() { wg.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(limit):
	}
}

// closeLater closes c now and returns the send of its close message.
func (m *mesh) closeLater(c *meshConn) func() {
	msg := m.prepare(c, rtcwire.MeshMessage{Reason: "left the call"})
	m.close(c, false, "")
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), meshSendTimeout)
		defer cancel()
		_ = m.sig.send(ctx, c.peer, rtcwire.MeshClose, msg)
	}
}

func (m *mesh) prepare(c *meshConn, msg rtcwire.MeshMessage) rtcwire.MeshMessage {
	msg.ConnectionID = c.id
	msg.Seq = m.outSeq[c.peer.MemberID]
	m.outSeq[c.peer.MemberID]++
	return msg
}

// sendSignal sends a to-device message on c; seq orders it however long the send takes.
func (m *mesh) sendSignal(c *meshConn, kind rtcwire.MeshKind, msg rtcwire.MeshMessage) {
	msg = m.prepare(c, msg)
	peer := c.peer
	go func() {
		for attempt := range 2 {
			ctx, cancel := context.WithTimeout(m.ctx, meshSendTimeout)
			err := m.sig.send(ctx, peer, kind, msg)
			cancel()
			if err == nil || m.ctx.Err() != nil {
				return
			}
			m.log.Warn().Err(err).Str("member_id", peer.MemberID).Stringer("kind", kind).Int("attempt", attempt+1).Msg("Failed to send full mesh signal")
			select {
			case <-m.ctx.Done():
				return
			case <-time.After(meshSendRetry):
			}
		}
	}()
}

func (m *mesh) sendControl(c *meshConn, msg rtcwire.ControlMessage) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if err := c.ctl.SendText(string(raw)); err != nil {
		m.fail(c, "control channel send failed")
	}
}

// iceServers returns the homeserver's TURN servers, and fetches them again in
// the background once they are about to expire.
func (m *mesh) iceServers() []webrtc.ICEServer {
	if !m.iceFetching && !time.Now().Before(m.iceUntil) {
		m.iceFetching = true
		go func() {
			ctx, cancel := context.WithTimeout(m.ctx, meshSendTimeout)
			resp, err := m.sig.turn(ctx)
			cancel()
			m.do(func() { m.setTurn(resp, err) })
		}()
	}
	return m.ice
}

func (m *mesh) setTurn(resp *mautrix.RespTurnServer, err error) {
	m.iceFetching = false
	m.iceUntil = time.Now().Add(meshTurnRetry)
	if err != nil {
		m.log.Debug().Err(err).Msg("No TURN servers for full mesh connections")
		return
	}
	m.ice = nil
	if resp != nil && len(resp.URIs) > 0 {
		m.ice = []webrtc.ICEServer{{URLs: resp.URIs, Username: resp.Username, Credential: resp.Password}}
		if resp.TTL > 0 {
			m.iceUntil = time.Now().Add(time.Duration(resp.TTL) * time.Second * 9 / 10)
		}
	}
}

// newPeerConnection creates c's connection and its control channel.
func (m *mesh) newPeerConnection(c *meshConn) error {
	ice := m.iceServers()
	cfg := webrtc.Configuration{ICEServers: ice}
	if m.relayOnly {
		if len(ice) == 0 {
			return errors.New("no relay server available for direct call")
		}
		cfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	pc, err := m.api.NewPeerConnection(cfg)
	if err != nil {
		return err
	}
	c.pc = pc
	m.statsMu.Lock()
	m.statsPeers[pc] = meshPeerRef{c.peer.MemberID, c.peer.UserID, c.role, pc}
	m.statsMu.Unlock()
	pc.OnICECandidate(func(cand *webrtc.ICECandidate) {
		m.do(func() { m.localCandidate(c, cand) })
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		m.do(func() {
			if c.closed {
				return
			}
			switch st {
			case webrtc.PeerConnectionStateFailed:
				m.fail(c, "connection failed")
			case webrtc.PeerConnectionStateConnected:
				m.log.Info().Str("member_id", c.peer.MemberID).Stringer("role", c.role).Msg("Full mesh connection is up")
			}
		})
	})
	if c.role == meshSubscriber {
		pc.OnTrack(func(t *webrtc.TrackRemote, r *webrtc.RTPReceiver) {
			m.do(func() { m.remoteTrack(c, t, r) })
		})
	}
	negotiated, id := true, rtcwire.MeshControlID
	ctl, err := pc.CreateDataChannel(rtcwire.MeshControlLabel, &webrtc.DataChannelInit{Negotiated: &negotiated, ID: &id})
	if err != nil {
		return err
	}
	c.ctl = ctl
	ctl.OnOpen(func() { m.do(func() { m.controlOpen(c) }) })
	ctl.OnClose(func() {
		m.do(func() {
			if !c.closed {
				m.fail(c, "control channel closed")
			}
		})
	})
	ctl.OnMessage(func(msg webrtc.DataChannelMessage) {
		if !msg.IsString {
			return
		}
		m.do(func() { m.control(c, msg.Data) })
	})
	return nil
}

// accept answers a subscribe by publishing the microphone to its sender.
func (m *mesh) accept(sig matrix.MeshSignal) {
	from := sig.From.MemberID
	if old := m.pubs[from]; old != nil {
		m.close(old, false, "")
	}
	c := &meshConn{role: meshPublisher, peer: sig.From, id: sig.Msg.ConnectionID, inUse: true, screenAudioInUse: true}
	if len(m.pubs) >= meshMaxPeers {
		m.log.Warn().Str("member_id", from).Int("limit", meshMaxPeers).Msg("Refusing a full mesh subscription")
		m.sendSignal(c, rtcwire.MeshClose, rtcwire.MeshMessage{Reason: "too many connections"})
		return
	}
	m.pubs[from] = c
	m.reportActive()
	if err := m.newPeerConnection(c); err != nil {
		m.fail(c, err.Error())
		return
	}
	tr, err := c.pc.AddTransceiverFromTrack(m.track, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly})
	if err != nil {
		m.fail(c, err.Error())
		return
	}
	c.sender = tr.Sender()
	go drainRTCP(c.sender)
	if satr, err := c.pc.AddTransceiverFromTrack(m.screenAudio, webrtc.RTPTransceiverInit{Direction: webrtc.RTPTransceiverDirectionSendonly}); err != nil {
		m.fail(c, err.Error())
		return
	} else {
		c.screenAudio = satr
		go drainRTCP(satr.Sender())
	}
	if err := m.attachVideo(c); err != nil {
		m.fail(c, err.Error())
		return
	}
	m.log.Info().Stringer("user_id", sig.From.UserID).Str("member_id", from).Msg("Publishing call audio over full mesh")
	m.offer(c, tr)
	m.deadline(c, meshConnectTimeout, "not connected")
}

func drainRTCP(s *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		if _, _, err := s.Read(buf); err != nil {
			return
		}
	}
}

func (m *mesh) offer(c *meshConn, tr *webrtc.RTPTransceiver) {
	offer, err := c.pc.CreateOffer(nil)
	if err == nil {
		err = c.pc.SetLocalDescription(offer)
	}
	if err != nil {
		m.fail(c, err.Error())
		return
	}
	c.mid = tr.Mid()
	desc := &rtcwire.SessionDescription{Type: rtcwire.SDPOffer, SDP: offer.SDP}
	c.offerOut = true
	m.sendSignal(c, rtcwire.MeshDescription, rtcwire.MeshMessage{Description: desc, TrackMetadata: m.trackMetadata(c)})
}

func (m *mesh) trackMetadata(c *meshConn) rtcwire.TrackMetadata {
	if c.mid == "" {
		return rtcwire.TrackMetadata{}
	}
	meta := rtcwire.TrackMetadata{c.mid: {Purpose: rtcwire.PurposeUserMedia, Muted: m.muted}}
	if c.screenAudio != nil && c.screenAudio.Mid() != "" {
		meta[c.screenAudio.Mid()] = rtcwire.TrackInfo{Purpose: rtcwire.PurposeScreenshare, Muted: !m.screenAudioActive}
	}
	for i, tr := range c.video {
		if tr != nil && tr.Mid() != "" {
			purpose := rtcwire.PurposeUserMedia
			if i == 1 {
				purpose = rtcwire.PurposeScreenshare
			}
			meta[tr.Mid()] = rtcwire.TrackInfo{Purpose: purpose, Muted: m.video[i].capture.Load() == nil}
		}
	}
	return meta
}

// handle acts on one to-device message, in seq order.
func (m *mesh) handle(sig matrix.MeshSignal) {
	from, cid := sig.From.MemberID, sig.Msg.ConnectionID
	if sig.Kind == rtcwire.MeshSubscribe {
		m.accept(sig)
		return
	}
	var c *meshConn
	switch {
	case m.subs[from] != nil && m.subs[from].id == cid:
		c = m.subs[from]
	case m.pubs[from] != nil && m.pubs[from].id == cid:
		c = m.pubs[from]
	default:
		m.log.Debug().Str("member_id", from).Stringer("kind", sig.Kind).Msg("Dropping a full mesh signal for another connection")
		return
	}
	switch sig.Kind {
	case rtcwire.MeshClose:
		m.log.Info().Str("member_id", from).Stringer("role", c.role).Str("reason", sig.Msg.Reason).Msg("Full mesh connection closed by peer")
		m.close(c, false, "")
		if c.role == meshSubscriber {
			m.backoff(from)
		}
	case rtcwire.MeshDescription:
		m.description(c, *sig.Msg.Description, sig.Msg.TrackMetadata)
	case rtcwire.MeshCandidates:
		m.remoteCandidates(c, sig.Msg.Candidates)
	}
}

func (m *mesh) description(c *meshConn, d rtcwire.SessionDescription, tracks rtcwire.TrackMetadata) {
	switch {
	case c.role == meshPublisher && d.Type == rtcwire.SDPAnswer:
		if !c.offerOut {
			return
		}
		if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: d.SDP}); err != nil {
			m.fail(c, err.Error())
			return
		}
		c.offerOut = false
		m.remoteReady(c)
		m.maybeSwitch(c)
	case c.role == meshSubscriber && d.Type == rtcwire.SDPOffer:
		if c.pc == nil {
			if err := m.newPeerConnection(c); err != nil {
				m.fail(c, err.Error())
				return
			}
			m.deadline(c, meshConnectTimeout, "not connected")
		}
		if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: d.SDP}); err != nil {
			m.fail(c, err.Error())
			return
		}
		c.tracks = tracks
		answer, err := c.pc.CreateAnswer(nil)
		if err == nil {
			err = c.pc.SetLocalDescription(answer)
		}
		if err != nil {
			m.fail(c, err.Error())
			return
		}
		m.remoteReady(c)
		desc := &rtcwire.SessionDescription{Type: rtcwire.SDPAnswer, SDP: answer.SDP}
		if c.switched {
			m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlDescription, Description: desc})
			m.sendConsumption(c)
		} else {
			m.sendSignal(c, rtcwire.MeshDescription, rtcwire.MeshMessage{Description: desc})
		}
	default:
		m.log.Debug().Str("member_id", c.peer.MemberID).Stringer("role", c.role).Str("type", d.Type).Msg("Ignoring an unexpected full mesh description")
	}
}

// remoteReady adds the candidates that arrived before the remote description.
func (m *mesh) remoteReady(c *meshConn) {
	c.remoteSet = true
	for _, cand := range c.remoteCand {
		if err := c.pc.AddICECandidate(cand); err != nil {
			m.log.Debug().Err(err).Str("member_id", c.peer.MemberID).Msg("Failed to add a full mesh ICE candidate")
		}
	}
	c.remoteCand = nil
}

func (m *mesh) remoteCandidates(c *meshConn, cands []rtcwire.ICECandidate) {
	for _, cand := range cands {
		init := webrtc.ICECandidateInit{Candidate: cand.Candidate, SDPMid: cand.SDPMid, SDPMLineIndex: cand.SDPMLineIndex, UsernameFragment: cand.UsernameFragment}
		if !c.remoteSet {
			if len(c.remoteCand) < meshHeldMax {
				c.remoteCand = append(c.remoteCand, init)
			}
			continue
		}
		if err := c.pc.AddICECandidate(init); err != nil {
			m.log.Debug().Err(err).Str("member_id", c.peer.MemberID).Msg("Failed to add a full mesh ICE candidate")
		}
	}
}

func (m *mesh) localCandidate(c *meshConn, cand *webrtc.ICECandidate) {
	if c.closed {
		return
	}
	if cand == nil {
		c.localCand = append(c.localCand, rtcwire.ICECandidate{Candidate: ""})
		m.flushCandidates(c)
		return
	}
	init := cand.ToJSON()
	c.localCand = append(c.localCand, rtcwire.ICECandidate{Candidate: init.Candidate, SDPMid: init.SDPMid, SDPMLineIndex: init.SDPMLineIndex, UsernameFragment: init.UsernameFragment})
	if c.candTimer == nil {
		c.candTimer = time.AfterFunc(meshCandidateBatch, func() { m.do(func() { m.flushCandidates(c) }) })
	}
}

func (m *mesh) flushCandidates(c *meshConn) {
	if c.candTimer != nil {
		c.candTimer.Stop()
		c.candTimer = nil
	}
	if c.closed || len(c.localCand) == 0 {
		return
	}
	cands := c.localCand
	c.localCand = nil
	if c.switched {
		m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlCandidates, Candidates: cands})
		return
	}
	m.sendSignal(c, rtcwire.MeshCandidates, rtcwire.MeshMessage{Candidates: cands})
}

func (m *mesh) controlOpen(c *meshConn) {
	if c.closed {
		return
	}
	c.ctlOpen = true
	c.up = true
	if c.timer != nil {
		c.timer.Stop()
	}
	if c.role == meshSubscriber {
		delete(m.retry, c.peer.MemberID)
		delete(m.notBefore, c.peer.MemberID)
	}
	m.maybeSwitch(c)
}

// maybeSwitch moves c's signalling to the control channel once MSC4575 allows it.
func (m *mesh) maybeSwitch(c *meshConn) {
	if c.switched || !c.ctlOpen || c.offerOut {
		return
	}
	c.switched = true
	m.flushCandidates(c)
	switch c.role {
	case meshPublisher:
		for i := range c.video {
			m.switchVideo(c, i)
		}
		m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlTrackMetadata, TrackMetadata: m.trackMetadata(c)})
	case meshSubscriber:
		m.sendConsumption(c)
	}
}

func (m *mesh) sendConsumption(c *meshConn) {
	unused := false
	meta := rtcwire.ConsumptionMetadata{}
	for mid, info := range c.tracks {
		if info.Purpose != rtcwire.PurposeUserMedia && info.Purpose != rtcwire.PurposeScreenshare {
			meta[mid] = rtcwire.Consumption{InUse: &unused}
		}
	}
	m.sendControl(c, rtcwire.ControlMessage{Type: rtcwire.ControlConsumptionMetadata, ConsumptionMetadata: meta})
}

func (m *mesh) isAudio(c *meshConn, mid string) bool {
	for _, t := range c.pc.GetTransceivers() {
		if t.Mid() == mid {
			return t.Kind() == webrtc.RTPCodecTypeAudio
		}
	}
	return false
}

// control handles a message from c's control channel.
func (m *mesh) control(c *meshConn, raw []byte) {
	if c.closed {
		return
	}
	msg, ok := rtcwire.ParseControlMessage(raw)
	if !ok {
		return
	}
	switch msg.Type {
	case rtcwire.ControlTrackMetadata:
		if c.role == meshSubscriber {
			c.tracks = msg.TrackMetadata
			for mid, t := range c.remoteVideo {
				if m.muteVideo != nil {
					info, ok := c.tracks[mid]
					m.muteVideo(t, !ok || info.Muted)
				}
			}
			m.sendConsumption(c)
		}
	case rtcwire.ControlConsumptionMetadata:
		if c.role == meshPublisher {
			m.consume(c, msg.ConsumptionMetadata)
		}
	case rtcwire.ControlDescription:
		m.description(c, *msg.Description, msg.TrackMetadata)
	case rtcwire.ControlCandidates:
		m.remoteCandidates(c, msg.Candidates)
	}
}

// consume stops or resumes the microphone for a subscriber, as it asks.
func (m *mesh) consume(c *meshConn, meta rtcwire.ConsumptionMetadata) {
	m.consumeVideo(c, meta)
	inUse := meta[c.mid].Used()
	if inUse == c.inUse || c.sender == nil {
		return
	}
	var track webrtc.TrackLocal
	if inUse {
		track = m.track
	}
	if err := c.sender.ReplaceTrack(track); err != nil {
		m.log.Debug().Err(err).Str("member_id", c.peer.MemberID).Msg("Failed to change the full mesh microphone track")
		return
	}
	c.inUse = inUse
	if c.screenAudio != nil {
		saInUse := meta[c.screenAudio.Mid()].Used()
		if saInUse != c.screenAudioInUse {
			var track webrtc.TrackLocal
			if saInUse {
				track = m.screenAudio
			}
			if err := c.screenAudio.Sender().ReplaceTrack(track); err != nil {
				m.log.Debug().Err(err).Str("member_id", c.peer.MemberID).Msg("Failed to change the full mesh screen audio track")
			} else {
				c.screenAudioInUse = saInUse
			}
		}
	}
}

// remoteTrack routes by both media kind and transceiver purpose.
func (m *mesh) remoteTrack(c *meshConn, t *webrtc.TrackRemote, r *webrtc.RTPReceiver) {
	if c.closed {
		return
	}
	mid := ""
	for _, tr := range c.pc.GetTransceivers() {
		if tr.Receiver() == r {
			mid = tr.Mid()
			break
		}
	}
	if t.Kind() == webrtc.RTPCodecTypeVideo {
		m.remoteVideo(c, mid, t)
		return
	}
	if t.Kind() != webrtc.RTPCodecTypeAudio {
		m.log.Debug().Str("member_id", c.peer.MemberID).Str("mid", mid).Msg("Ignoring a full mesh track")
		return
	}
	purpose := c.tracks[mid].Purpose
	if purpose == rtcwire.PurposeScreenshare {
		if c.playing[mid] {
			return
		}
		c.playing[mid] = true
		m.log.Info().Str("member_id", c.peer.MemberID).Str("mid", mid).Msg("Receiving screen share audio over full mesh")
		if m.onScreenAudio != nil {
			m.onScreenAudio(meshIdentity(c.peer.MemberID), t)
		}
		return
	}
	if purpose != rtcwire.PurposeUserMedia {
		m.log.Debug().Str("member_id", c.peer.MemberID).Str("mid", mid).Msg("Ignoring a full mesh track")
		return
	}
	if c.playing[mid] {
		return
	}
	c.playing[mid] = true
	m.log.Info().Str("member_id", c.peer.MemberID).Str("mid", mid).Msg("Receiving call audio over full mesh")
	if m.onTrack != nil {
		m.onTrack(meshIdentity(c.peer.MemberID), t)
	}
}
