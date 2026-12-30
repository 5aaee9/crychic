// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix/calls"
	"crychic/internal/mediacodec/opus"
	"crychic/internal/state"
)

const (
	frameDuration = 20 * time.Millisecond
	// keyRotationDelay gives members time to receive a new key before it is used.
	keyRotationDelay = 5 * time.Second
	// keyRotationDebounce batches membership changes into one key rotation.
	keyRotationDebounce = time.Second
	// keyRotationPeriod rotates the key even when nobody comes or goes.
	keyRotationPeriod = 30 * time.Minute
	statusInterval    = 100 * time.Millisecond
	// speakingLevel is the RMS above which a member counts as speaking.
	speakingLevel = 0.02
	speakingHold  = 300 * time.Millisecond
	// reconnectFor is how long a lost SFU connection is retried before the call ends.
	reconnectFor   = time.Minute
	reconnectEvery = 2 * time.Second
	leaveTimeout   = 5 * time.Second
	// unknownGrace is how long an SFU participant may go unmatched before it is reported.
	unknownGrace = 10 * time.Second
	// leaveWait covers a teardown's renewal and leave requests.
	leaveWait = 20 * time.Second
	// keySendTimeout bounds one attempt so a stalled request cannot hold the key back.
	keySendTimeout = 10 * time.Second
)

// keyRetryBackoff spaces out retries of a key share that failed; the last step repeats.
var keyRetryBackoff = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second}

// voiceResumeEvery spaces out the tries to start interrupted call audio again on
// iOS. nsgo keeps the audio session for a second after its use, and a start within
// that second does not activate it again, so this must be longer.
var voiceResumeEvery = 2 * time.Second

// AudioPrefs are the user's call audio settings.
type AudioPrefs struct {
	InputDevice             string
	OutputDevice            string
	DisableEchoCancellation bool
	DisableNoiseSuppression bool
	DisableAutoGainControl  bool
	PushToTalk              bool
	Route                   calls.CallRoute
}

var opusCapability = webrtc.RTPCodecCapability{
	MimeType:    webrtc.MimeTypeOpus,
	ClockRate:   opus.SampleRate,
	Channels:    2,
	SDPFmtpLine: "minptime=10;useinbandfec=1",
}

// Controller runs at most one call, on whichever account it belongs to.
type Controller struct {
	log zerolog.Logger

	mu       sync.Mutex
	call     *call
	st       state.ActiveCall
	onChange func(state.ActiveCall)
	// leaving is closed once every call being torn down has sent its leave.
	leaving            chan struct{}
	leavers            int
	cuesOff            atomic.Bool
	mix                peerMix
	screenRestoreToken atomic.Pointer[string]
}

// trackLeave records a teardown in progress; call the result when it is done.
func (c *Controller) trackLeave() func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.leavers == 0 {
		c.leaving = make(chan struct{})
	}
	c.leavers++
	ch := c.leaving
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.leavers--
		if c.leavers == 0 {
			close(ch)
		}
	}
}

// waitLeaves waits, up to limit, for earlier calls to finish leaving, so their
// leave cannot land after, and overwrite, the next call's membership.
func (c *Controller) waitLeaves(limit time.Duration) bool {
	c.mu.Lock()
	ch := c.leaving
	pending := c.leavers > 0
	c.mu.Unlock()
	if !pending {
		return true
	}
	select {
	case <-ch:
		return true
	case <-time.After(limit):
		return false
	}
}

func NewController(log zerolog.Logger) *Controller {
	return &Controller{log: log}
}

// SetCues turns the join and leave sounds on or off, also mid-call.
func (c *Controller) SetCues(on bool) { c.cuesOff.Store(!on) }

// OnChange sets the state listener, called on background goroutines.
func (c *Controller) OnChange(fn func(state.ActiveCall)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onChange = fn
}

// State returns the current call state.
func (c *Controller) State() state.ActiveCall {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.st
}

func (c *Controller) update(fn func(st *state.ActiveCall)) {
	c.mu.Lock()
	fn(&c.st)
	c.unlockAndNotify()
}

func (c *Controller) unlockAndNotify() {
	st, cb := c.st, c.onChange
	c.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

// Availability says why a call cannot start here, or CallFailureNone.
func Availability(cx *core.Scope, svc *calls.Calls) (state.CallFailure, []calls.RTCFeature) {
	if sup := svc.RTCSupport(); !sup.Available() {
		return state.CallFailureServer, sup.Missing
	}
	if !voice.Supported(cx) {
		return state.CallFailureAudio, nil
	}
	return state.CallFailureNone, nil
}

// Join starts this device's call in roomID; it blocks, so run it off the UI thread.
func (c *Controller) Join(cx *core.Scope, svc *calls.Calls, accountKey string, roomID id.RoomID, roomName string, prefs AudioPrefs) error {
	c.mu.Lock()
	if c.call != nil {
		c.mu.Unlock()
		return calls.ErrAlreadyInCall
	}
	c.st = state.ActiveCall{
		AccountKey:   accountKey,
		RoomID:       roomID,
		RoomName:     roomName,
		Phase:        state.CallConnecting,
		Capabilities: state.CallCapabilities{Audio: true},
		Muted:        prefs.PushToTalk,
		PushToTalk:   prefs.PushToTalk,
		InputDevice:  prefs.InputDevice,
		OutputDevice: prefs.OutputDevice,
	}
	ctx, cancel := context.WithCancel(context.Background())
	k := &call{ctl: c, svc: svc, roomID: roomID, ctx: ctx, cancel: cancel, conns: map[string]*sfuConn{}, connecting: map[string]bool{}, out: make(chan []byte, sendQueue),
		rings: map[string]*keyRing{}, streamCount: map[string]int{}, members: map[string]calls.CallMember{}, speaking: map[string]time.Time{}}
	c.call = k
	c.unlockAndNotify()
	if !c.waitLeaves(leaveWait) {
		c.log.Warn().Stringer("room_id", roomID).Msg("Joining before the previous call finished leaving")
	}
	if err := k.start(cx, prefs); err != nil {
		k.teardown(calls.LeaveReasonTransportError)
		c.mu.Lock()
		if c.call != k {
			c.mu.Unlock()
			return err
		}
		c.call = nil
		if k.loggedOut() {
			c.st = state.ActiveCall{}
		} else {
			setFailure(&c.st, err)
		}
		c.unlockAndNotify()
		return err
	}
	return nil
}

// FeatureKey names a missing homeserver feature in state.ActiveCall.Missing.
func FeatureKey(f calls.RTCFeature) string {
	switch f {
	case calls.RTCFeatureStickyEvents:
		return "sticky"
	default:
		return "rtc"
	}
}

// Leave ends the call.
func (c *Controller) Leave() {
	defer c.trackLeave()()
	c.mu.Lock()
	k := c.call
	c.call = nil
	c.mu.Unlock()
	if k != nil {
		k.teardown(event.RTCLeaveCodeLeave)
	}
	c.update(func(st *state.ActiveCall) { *st = state.ActiveCall{} })
}

// Dismiss clears a failed call's state.
func (c *Controller) Dismiss() {
	c.update(func(st *state.ActiveCall) {
		if st.Phase == state.CallFailed {
			*st = state.ActiveCall{}
		}
	})
}

func (c *Controller) current() *call {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.call
}

// SetMuted mutes or unmutes the microphone.
func (c *Controller) SetMuted(muted bool) {
	if k := c.current(); k != nil {
		k.setMuted(muted)
		c.update(func(st *state.ActiveCall) { st.Muted = muted })
	}
}

// SetPeerVolume sets how loud user plays in this and later calls, 1 being
// unchanged and 0 silent.
func (c *Controller) SetPeerVolume(user id.UserID, volume float32) { c.mix.setVolume(user, volume) }

// SetPeerAutoLevel turns balancing the loudness of other members on or off.
func (c *Controller) SetPeerAutoLevel(on bool) { c.mix.noAutoLevel.Store(!on) }

// SetPushToTalk switches between voice activity and push to talk.
func (c *Controller) SetPushToTalk(on bool) {
	if k := c.current(); k != nil {
		k.setMuted(true)
		c.update(func(st *state.ActiveCall) { st.PushToTalk, st.Talking, st.Muted = on, false, true })
	}
}

// SetTalking opens or closes the microphone while push to talk is on.
func (c *Controller) SetTalking(talking bool) {
	k := c.current()
	if k == nil || !c.State().PushToTalk {
		return
	}
	k.setMuted(!talking)
	c.update(func(st *state.ActiveCall) { st.Talking, st.Muted = talking, !talking })
}

// SetDevices switches audio devices; the session reopens, so this blocks.
func (c *Controller) SetDevices(cx *core.Scope, prefs AudioPrefs) error {
	k := c.current()
	if k == nil {
		return nil
	}
	if err := k.openAudio(cx, prefs); err != nil {
		return err
	}
	c.update(func(st *state.ActiveCall) { st.InputDevice, st.OutputDevice = prefs.InputDevice, prefs.OutputDevice })
	return nil
}

// SetOutputRoute picks where the call plays on a phone, as long as it runs;
// the session's routing blocks until the system answers.
func (c *Controller) SetOutputRoute(route voice.OutputRoute) error {
	k := c.current()
	if k == nil {
		return nil
	}
	if err := k.setOutputRoute(route); err != nil {
		return err
	}
	c.update(func(st *state.ActiveCall) { st.OutputRoute = route })
	return nil
}

// call is one running call.
type call struct {
	video      videoFeeds
	stats      callStatsCollector
	audioPrefs AudioPrefs
	ctl        *Controller
	svc        *calls.Calls
	roomID     id.RoomID
	ctx        context.Context
	cancel     context.CancelFunc

	session   *calls.CallSession
	self      id.UserID
	encrypted bool
	// dm calls end once everyone else has left, as compat(element-call) does for direct chats.
	dm          bool
	othersSeen  bool
	endingAlone bool
	started     atomic.Bool
	sendStarted atomic.Bool
	meshActive  atomic.Bool
	testVP9     bool
	// sendKeyFn replaces SendCallKey in tests.
	sendKeyFn func(ctx context.Context, key []byte, index int) error
	// startVoiceFn replaces starting the voice session in tests.
	startVoiceFn func() error

	audioMu sync.Mutex
	// outputRoute is where the call plays on a phone, kept under audioMu for each session it opens.
	outputRoute voice.OutputRoute
	cx          *core.Scope
	voice       *voice.Session
	eng         *engine
	muted       bool
	out         chan []byte
	invited     bool

	track   *lksdk.LocalTrack
	pub     *lksdk.LocalTrackPublication
	publish *sfuConn
	// mesh is set, under audioMu, before the call starts when this device publishes over full mesh.
	mesh *mesh

	mu          sync.Mutex
	conns       map[string]*sfuConn
	connecting  map[string]bool
	rings       map[string]*keyRing
	streamCount map[string]int
	members     map[string]calls.CallMember
	cues        memberCues
	own         keyRing
	ownIndex    int
	rotate      *time.Timer
	speaking    map[string]time.Time
	// unknownSince is when each unmatched SFU participant was first seen.
	unknownSince map[string]time.Time
	lost         time.Time
}

func (k *call) log() *zerolog.Logger { return &k.ctl.log }

func (k *call) start(cx *core.Scope, prefs AudioPrefs) error {
	k.encrypted = k.svc.RoomIsEncrypted(k.roomID)
	k.self = k.svc.SelfUserID()
	k.dm = k.svc.RoomDMUser(k.roomID) != ""
	began := time.Now()
	sess, err := k.svc.BeginCallWithRoute(k.ctx, k.roomID, prefs.Route)
	if err != nil {
		return failAt(state.CallFailureHomeserver, "", err)
	}
	k.session = sess
	k.ctl.update(func(st *state.ActiveCall) { st.LocalMemberID = sess.MemberID })
	if sess.FullMesh {
		m, err := newMesh(k.ctx, k.log(), callMeshSignaler{k}, sess.MemberID, k.wantMesh, k.meshTrack, k.meshGone, meshOptions{
			relayOnly:     sess.FullMeshRelayOnly,
			initialTurn:   sess.InitialTurn,
			onActive:      k.meshActiveChanged,
			onVideo:       k.meshVideoTrack,
			muteVideo:     k.muteVideo,
			onScreenAudio: k.meshScreenAudio,
		})
		if err != nil {
			return err
		}
		k.audioMu.Lock()
		k.mesh = m
		k.audioMu.Unlock()
		// Subscribes may come in as soon as the membership is out.
		k.svc.SetMeshHandler(m.signal)
	}
	beginDur := time.Since(began)
	mark := time.Now()
	if err := k.openAudio(cx, prefs); err != nil {
		return err
	}
	audioDur := time.Since(mark)
	k.setMuted(prefs.PushToTalk)
	var ownKey0 []byte
	// Full mesh media needs no keys of its own: DTLS encrypts it end to end.
	if k.encrypted && sess.HasSFU() {
		ownKey0 = newMediaKey(calls.CallKeyLength)
		_ = k.own.set(0, ownKey0)
		k.own.use(0)
	}
	// Populate known members and received keys before dialing the SFU so tracks
	// that subscribe during JoinWithContextAndToken match immediately.
	k.syncState(false)
	k.logStartDiagnostics()
	k.svc.SetCallObserver(func(roomID id.RoomID) {
		if roomID == k.roomID {
			k.syncState(k.started.Load())
		}
	})
	var announceDur, connectDur time.Duration
	if sess.HasSFU() {
		announceDur, connectDur, err = k.connectAndAnnounce(ownKey0)
	} else {
		mark = time.Now()
		err = failAt(state.CallFailureAnnounce, "", sess.Announce(k.ctx))
		announceDur = time.Since(mark)
		if err == nil && k.sendStarted.CompareAndSwap(false, true) {
			go k.sendLoop()
		}
	}
	if err != nil {
		return err
	}
	k.log().Info().Stringer("room_id", k.roomID).
		Dur("begin_call", beginDur).Dur("open_audio", audioDur).
		Dur("connect_sfu", connectDur).Dur("announce", announceDur).
		Dur("total", time.Since(began)).Msg("Joined call")
	k.ctl.update(func(st *state.ActiveCall) {
		st.Capabilities = videoCapabilities(cx)
		st.Phase, st.StartedAt, st.Encrypted, st.DirectCall = state.CallConnected, time.Now(), k.encrypted, k.directCallMode(k.meshActive.Load())
	})
	if len(k.svc.CallMembers(k.roomID)) <= 1 {
		if err := k.svc.InviteToCall(k.ctx, k.session); err != nil {
			k.log().Warn().Err(err).Msg("Failed to send call invite")
		} else {
			k.invited = true
		}
	}
	k.started.Store(true)
	k.playCue(CueJoin)
	k.sync()
	go k.statusLoop()
	go k.statsLoop()
	return nil
}

// connectAndAnnounce connects to the SFU and, like compat(element-call),
// announces the membership while it connects, so peers see this device and
// share their keys by the time its audio arrives. The membership may carry the
// endpoint the token resolved, so it waits for the token.
func (k *call) connectAndAnnounce(ownKey0 []byte) (announceDur, connectDur time.Duration, err error) {
	announced := make(chan error, 1)
	announcing := false
	mark := time.Now()
	connectErr := k.connectPublish(func() {
		announcing = true
		go func() {
			began := time.Now()
			err := k.session.Announce(k.ctx)
			announceDur = time.Since(began)
			if err == nil && k.encrypted && len(ownKey0) > 0 {
				k.sendInitialKey(ownKey0)
			}
			announced <- failAt(state.CallFailureAnnounce, "", err)
		}()
	})
	connectDur = time.Since(mark)
	var announceErr error
	if announcing {
		// Even after a failed connect, wait so teardown knows whether to send the leave.
		announceErr = <-announced
	}
	return announceDur, connectDur, errors.Join(connectErr, announceErr)
}

// openVoice opens the session on cx's goroutine, which registers cleanup and may ask for mic permission.
func openVoice(ctx context.Context, cx *core.Scope, cfg voice.Config) (*voice.Session, error) {
	if cx == nil || cx.Disposed() {
		return nil, voice.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		sess *voice.Session
		err  error
	}
	done := make(chan result, 1)
	var cancelled atomic.Bool
	cx.Post(func() {
		if cancelled.Load() || ctx.Err() != nil {
			done <- result{nil, context.Canceled}
			return
		}
		sess, err := voice.Open(cx, cfg)
		done <- result{sess, err}
	})
	// Scope.Post silently drops the callback if cx is disposed before it runs.
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case r := <-done:
			return r.sess, r.err
		case <-ctx.Done():
			cancelled.Store(true)
			go func() {
				select {
				case r := <-done:
					if r.sess != nil {
						r.sess.Close()
					}
				case <-time.After(5 * time.Second):
				}
			}()
			return nil, ctx.Err()
		case <-tick.C:
			if cx.Disposed() {
				cancelled.Store(true)
				select {
				case r := <-done:
					if r.sess != nil {
						r.sess.Close()
					}
				default:
				}
				return nil, voice.ErrClosed
			}
		}
	}
}

// openAudio opens, or reopens with new devices, the voice session.
func (k *call) openAudio(cx *core.Scope, prefs AudioPrefs) error {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	if k.voice != nil {
		k.voice.Close()
		k.voice = nil
	}
	var eng *engine
	sess, err := openVoice(k.ctx, cx, voice.Config{
		SampleRate:              opus.SampleRate,
		Channels:                opus.Channels,
		FrameDuration:           frameDuration,
		InputDevice:             prefs.InputDevice,
		OutputDevice:            prefs.OutputDevice,
		Route:                   k.outputRoute,
		DisableEchoCancellation: prefs.DisableEchoCancellation,
		DisableNoiseSuppression: prefs.DisableNoiseSuppression,
		DisableAutoGainControl:  prefs.DisableAutoGainControl,
		OnCapture: func(samples []float32) {
			if eng != nil {
				eng.onCapture(samples)
			}
		},
		OnRender: func(buf []float32) int {
			if eng == nil {
				return 0
			}
			return eng.onRender(buf)
		},
		OnInterrupt: func(err error) {
			k.log().Warn().Err(err).Msg("Call audio interrupted")
			if runtime.GOOS == "ios" {
				go k.resumeVoice()
			} else {
				_ = k.startVoice()
			}
		},
	})
	if err != nil {
		return err
	}
	f := sess.Format()
	next, err := newEngine(f.SampleRate, f.Channels, k.out)
	if err != nil {
		sess.Close()
		return err
	}
	if k.eng != nil {
		_ = k.eng.enc.Close()
		for _, s := range *k.eng.streams.Load() {
			next.addStream(s)
		}
	}
	k.log().Info().Msg("Call audio encoder opened")
	eng = next
	k.eng = next
	k.voice = sess
	k.cx = cx
	k.audioPrefs = prefs
	sess.SetMuted(k.muted)
	if err := sess.Start(); err != nil {
		return err
	}
	k.ctl.update(func(st *state.ActiveCall) {
		st.EchoCancellation = f.Processing.EchoCancellation
		st.NoiseSuppression = f.Processing.NoiseSuppression
	})
	return nil
}

// resumeVoice starts call audio again after iOS interrupted it, retrying until
// the system allows it or the call ends. iOS refuses while a phone call has the
// audio, and only the start of an interruption is reported, not its end.
func (k *call) resumeVoice() {
	began := time.Now()
	for attempt := 1; ; attempt++ {
		select {
		case <-k.ctx.Done():
			return
		case <-time.After(voiceResumeEvery):
		}
		err := k.startVoice()
		if err == nil {
			k.log().Info().Int("attempts", attempt).Dur("duration", time.Since(began)).Msg("Resumed call audio")
			return
		}
		if k.ctx.Err() != nil || errors.Is(err, voice.ErrClosed) {
			return
		}
		k.log().Debug().Err(err).Int("attempt", attempt).Msg("Cannot resume call audio yet")
	}
}

func (k *call) startVoice() error {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	switch {
	case k.startVoiceFn != nil:
		return k.startVoiceFn()
	case k.voice == nil:
		return voice.ErrClosed
	default:
		return k.voice.Start()
	}
}

func (k *call) setOutputRoute(route voice.OutputRoute) error {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	k.outputRoute = route
	if k.voice == nil {
		return nil
	}
	return k.voice.SetOutputRoute(route)
}

func (k *call) setMuted(muted bool) {
	k.audioMu.Lock()
	k.muted = muted
	if k.voice != nil {
		k.voice.SetMuted(muted)
	}
	m := k.mesh
	k.audioMu.Unlock()
	if k.pub != nil {
		k.pub.SetMuted(muted)
	}
	if m != nil {
		m.setMuted(muted)
	}
}

func (k *call) engine() *engine {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	return k.eng
}

func (k *call) events() sfuEvents {
	return sfuEvents{
		video: k.sfuVideo, muteVideo: k.muteVideo, trackSubscribed: k.trackSubscribed,
		trackUnsubscribed: k.trackUnsubscribed,
		participantsSeen:  k.countUnknown,
		quality: func(q livekit.ConnectionQuality) {
			k.ctl.update(func(st *state.ActiveCall) { st.Quality = qualityOf(q) })
		},
		disconnected: k.disconnected,
		reconnecting: func(on bool) {
			k.ctl.update(func(st *state.ActiveCall) {
				if st.Active() {
					st.Phase = map[bool]state.CallPhase{true: state.CallReconnecting, false: state.CallConnected}[on]
				}
			})
		},
	}
}

func qualityOf(q livekit.ConnectionQuality) state.CallQuality {
	switch q {
	case livekit.ConnectionQuality_EXCELLENT, livekit.ConnectionQuality_GOOD:
		return state.CallQualityGood
	case livekit.ConnectionQuality_POOR:
		return state.CallQualityFair
	case livekit.ConnectionQuality_LOST:
		return state.CallQualityPoor
	default:
		return state.CallQualityUnknown
	}
}

// connectPublish connects to the SFU the call publishes on and publishes the mic.
// onToken, if set, runs once the token is in hand, alongside the SFU connection.
func (k *call) connectPublish(onToken func()) error {
	pubKey := k.session.SFUKey(k.session.SFU)
	k.mu.Lock()
	k.connecting[pubKey] = true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		delete(k.connecting, pubKey)
		k.mu.Unlock()
	}()
	began := time.Now()
	token, err := k.svc.CallToken(k.ctx, k.session, k.session.SFU)
	if err != nil {
		return err
	}
	tokenDur := time.Since(began)
	if onToken != nil {
		onToken()
	}
	mark := time.Now()
	conn, err := connectSFU(k.ctx, pubKey, k.session.SFU.URL, token, k.events(), sfuCodecs(k.encrypted, decodableVideo()))
	if err != nil {
		return sfuFailAt(k.session.SFU.URL, err)
	}
	connectDur := time.Since(mark)
	mark = time.Now()
	var opts []lksdk.LocalTrackOptions
	encryption := livekit.Encryption_NONE
	if k.encrypted {
		enc, err := lksdk.NewFrameEncryptor(&k.own, lksdk.CodecOpus)
		if err != nil {
			conn.close()
			return err
		}
		opts = append(opts, lksdk.WithFrameEncryptor(enc))
		encryption = livekit.Encryption_GCM
	}
	track, err := lksdk.NewLocalSampleTrack(opusCapability, opts...)
	if err != nil {
		conn.close()
		return err
	}
	pub, err := conn.room.LocalParticipant.PublishTrack(track, &lksdk.TrackPublicationOptions{
		Name:       "microphone",
		Source:     livekit.TrackSource_MICROPHONE,
		Encryption: encryption,
	})
	if err != nil {
		conn.close()
		return sfuFailAt(k.session.SFU.URL, err)
	}
	k.mu.Lock()
	k.publish, k.track, k.pub = conn, track, pub
	k.conns[conn.url] = conn
	delete(k.connecting, pubKey)
	k.mu.Unlock()
	k.log().Info().Str("sfu", pubKey).Dur("token", tokenDur).Dur("connect", connectDur).Dur("publish", time.Since(mark)).Msg("Published call audio")
	pub.SetMuted(k.muted)
	if first := k.sendStarted.CompareAndSwap(false, true); first {
		go k.sendLoop()
	}
	return nil
}

// sendLoop sends encoded frames from the audio thread to the published track.
func (k *call) sendLoop() {
	for {
		select {
		case <-k.ctx.Done():
			return
		case pkt := <-k.out:
			k.mu.Lock()
			track := k.track
			k.mu.Unlock()
			if track != nil {
				_ = track.WriteSample(media.Sample{Data: pkt, Duration: frameDuration}, nil)
			}
			if k.mesh != nil {
				k.mesh.write(pkt)
			}
		}
	}
}

// sync follows the room's members: their SFUs, keys, and this device's key rotation.
func (k *call) sync() {
	k.syncState(true)
}

func (k *call) syncState(full bool) {
	if k.ctx.Err() != nil {
		return
	}
	members := map[string]calls.CallMember{}
	for _, m := range k.svc.CallMembers(k.roomID) {
		if m.MemberID == k.session.MemberID {
			continue
		}
		members[participantIdentity(m.UserID, m.MemberID)] = m
		if k.wantMesh(m) {
			members[meshIdentity(m.MemberID)] = m
		}
	}
	k.mu.Lock()
	changed := !mapKeysEqual(members, k.members)
	k.members = members
	endAlone := full && k.othersLeftLocked()
	var joined, leaving bool
	if full {
		users := make(map[id.UserID]bool, len(members))
		for _, m := range members {
			users[m.UserID] = true
		}
		joined = k.cues.update(users, time.Now())
		leaving = k.cues.leaving()
	}
	var connect []calls.CallSFU
	if full {
		for _, m := range members {
			key := k.session.SFUKey(m.SFU)
			if key == "" || k.connecting[key] || k.wantMesh(m) {
				continue
			}
			if _, ok := k.conns[key]; !ok {
				k.connecting[key] = true
				connect = append(connect, m.SFU)
			}
		}
	}
	k.pruneRingsLocked(members)
	k.mu.Unlock()
	// Leave pending SFU tracks alive until their member event arrives.
	k.removeVideo(func(v *videoFeed) bool { return v.MemberID != "" && v.track != nil && k.videoMember(v) == "" })
	if endAlone {
		k.log().Info().Stringer("room_id", k.roomID).Msg("Leaving the direct call: everyone else left")
		go k.end(event.RTCLeaveCodeLeave)
		return
	}
	if joined {
		k.playCue(CueJoin)
	}
	if leaving {
		time.AfterFunc(cueLeaveGrace, k.settleLeaveCues)
	}

	for _, sfu := range connect {
		go k.connectSubscriber(sfu)
	}
	if full && k.mesh != nil {
		k.mesh.sync()
	}
	if k.encrypted {
		for _, key := range k.svc.CallKeys(k.ctx, k.roomID) {
			identity := participantIdentity(key.UserID, key.MemberID)
			r := k.ring(identity)
			installed := !r.hasKey(key.Index)
			_ = r.set(key.Index, key.Key)
			if installed {
				k.log().Info().Stringer("user_id", key.UserID).Str("member_id", key.MemberID).Int("key_index", key.Index).Str("identity", identity).Msg("Loaded peer call media key")
			}
		}
		if full && changed && k.session.HasSFU() {
			k.scheduleRotation()
		}
	}
	if full {
		k.countUnknown()
	}
}

// settleLeaveCues plays the leave cue for members still gone after the grace period.
func (k *call) settleLeaveCues() {
	if k.ctx.Err() != nil {
		return
	}
	k.mu.Lock()
	left := k.cues.due(time.Now())
	k.mu.Unlock()
	if left {
		k.playCue(CueLeave)
	}
}

// playLeaveCue plays this device's own leave cue on its own output, since the
// call audio is already closed. The output is opened on cx's goroutine because
// it registers with the reactive graph; teardown runs on another goroutine.
func (k *call) playLeaveCue(cx *core.Scope, device string) {
	if k.ctl.cuesOff.Load() || cx == nil || cx.Disposed() {
		return
	}
	cx.Post(func() { k.openLeaveCue(cx, device) })
}

func (k *call) openLeaveCue(cx *core.Scope, device string) {
	p := newCuePlayer(CueLeave)
	out, err := audio.NewOutput(cx, audio.OutputConfig{
		SampleRate: cueRate,
		Channels:   1,
		Device:     device,
		Render: func(buf []float32) int {
			clear(buf)
			p.mix(buf)
			return len(buf)
		},
	})
	if err != nil {
		k.log().Debug().Err(err).Msg("Cannot play the leave cue")
		return
	}
	if err := out.Start(); err != nil {
		out.Close()
		return
	}
	time.AfterFunc(cueOutputHold, out.Close)
}

func (k *call) playCue(c Cue) {
	if k.ctl.cuesOff.Load() {
		return
	}
	if eng := k.engine(); eng != nil {
		eng.playCue(c)
	}
}

// othersLeftLocked reports, once per call, that a direct call lost its last other user.
func (k *call) othersLeftLocked() bool {
	others := false
	for _, m := range k.members {
		if m.UserID != k.self {
			others = true
			break
		}
	}
	if others {
		k.othersSeen = true
		return false
	}
	if !k.dm || !k.othersSeen || k.endingAlone {
		return false
	}
	k.endingAlone = true
	return true
}

// end leaves the call on this device's own initiative and clears the call state.
func (k *call) end(code string) {
	defer k.ctl.trackLeave()()
	k.ctl.mu.Lock()
	if k.ctl.call != k {
		k.ctl.mu.Unlock()
		return
	}
	k.ctl.call = nil
	k.ctl.mu.Unlock()
	k.teardown(code)
	k.ctl.update(func(st *state.ActiveCall) { *st = state.ActiveCall{} })
}

func (k *call) pruneRingsLocked(members map[string]calls.CallMember) {
	for identity := range k.rings {
		if _, ok := members[identity]; !ok && k.streamCount[identity] == 0 {
			delete(k.rings, identity)
		}
	}
}

func (k *call) logStartDiagnostics() {
	k.mu.Lock()
	ids := make([]string, 0, len(k.members))
	for id := range k.members {
		ids = append(ids, id)
	}
	k.mu.Unlock()
	slices.Sort(ids)
	k.log().Info().
		Stringer("room_id", k.roomID).
		Bool("encrypted", k.encrypted).
		Str("member_id", k.session.MemberID).
		Str("sfu", k.session.SFUKey(k.session.SFU)).
		Bool("full_mesh", k.session.FullMesh).
		Int("member_identities", len(ids)).
		Strs("identities", ids).
		Msg("Starting call media session")
}

func (k *call) sendInitialKey(key []byte) {
	k.mu.Lock()
	if k.rotate == nil && k.ctx.Err() == nil {
		k.rotate = time.AfterFunc(keyRotationPeriod, k.rotateKey)
	}
	k.mu.Unlock()
	go k.shareKey(key, 0)
}

func (k *call) sendKey(ctx context.Context, key []byte, index int) error {
	if k.sendKeyFn != nil {
		return k.sendKeyFn(ctx, key, index)
	}
	return k.svc.SendCallKey(ctx, k.session, key, index)
}

// shareKey sends key to the current members, retrying until it is delivered, nobody
// is left to receive it, a newer key replaces it, or the call ends.
func (k *call) shareKey(key []byte, index int) {
	began := time.Now()
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(k.ctx, keySendTimeout)
		err := k.sendKey(ctx, key, index)
		cancel()
		switch {
		case err == nil:
			k.log().Info().Stringer("room_id", k.roomID).Int("key_index", index).Int("attempts", attempt+1).Dur("duration", time.Since(began)).Msg("Shared call media key")
			return
		case errors.Is(err, calls.ErrNoCallKeyRecipients):
			// Whoever joins later triggers a rotation, which shares a fresh key.
			k.log().Info().Stringer("room_id", k.roomID).Int("key_index", index).Msg("No call key recipients yet")
			return
		}
		if k.ctx.Err() != nil {
			return
		}
		wait := keyRetryBackoff[min(attempt, len(keyRetryBackoff)-1)]
		k.log().Warn().Err(err).Stringer("room_id", k.roomID).Int("key_index", index).Int("attempt", attempt+1).Dur("retry_in", wait).Msg("Failed to share call media key")
		select {
		case <-k.ctx.Done():
			return
		case <-time.After(wait):
		}
		k.mu.Lock()
		superseded := k.ownIndex != index
		k.mu.Unlock()
		if superseded {
			return
		}
	}
}

func mapKeysEqual[V any](a, b map[string]V) bool {
	if len(a) != len(b) {
		return false
	}
	for key := range a {
		if _, ok := b[key]; !ok {
			return false
		}
	}
	return true
}

func (k *call) ring(identity string) *keyRing {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.rings == nil {
		k.rings = map[string]*keyRing{}
	}
	r := k.rings[identity]
	if r == nil {
		r = &keyRing{}
		k.rings[identity] = r
	}
	return r
}

// retainStream pins identity's keyRing while a subscribed remote track holds a
// reference to it, preventing sync() from replacing the ring mid-stream.
func (k *call) retainStream(identity string, needRing bool) *keyRing {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.streamCount == nil {
		k.streamCount = map[string]int{}
	}
	k.streamCount[identity]++
	if !needRing {
		return nil
	}
	if k.rings == nil {
		k.rings = map[string]*keyRing{}
	}
	r := k.rings[identity]
	if r == nil {
		r = &keyRing{}
		k.rings[identity] = r
	}
	return r
}

func (k *call) releaseStream(identity string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if n := k.streamCount[identity]; n <= 1 {
		delete(k.streamCount, identity)
		if _, ok := k.members[identity]; !ok {
			delete(k.rings, identity)
		}
	} else {
		k.streamCount[identity] = n - 1
	}
}

func (k *call) connectSubscriber(sfu calls.CallSFU) {
	key := k.session.SFUKey(sfu)
	defer func() {
		k.mu.Lock()
		delete(k.connecting, key)
		k.mu.Unlock()
	}()
	token, err := k.svc.CallToken(k.ctx, k.session, sfu)
	if err != nil {
		k.log().Warn().Err(err).Str("sfu", key).Msg("No token for a member's call server")
		return
	}
	conn, err := connectSFU(k.ctx, key, sfu.URL, token, k.events(), sfuCodecs(k.encrypted, decodableVideo()))
	if err != nil {
		k.log().Warn().Err(err).Str("sfu", key).Msg("Failed to connect to a member's call server")
		return
	}
	k.mu.Lock()
	if _, dup := k.conns[key]; dup || k.ctx.Err() != nil {
		k.mu.Unlock()
		conn.close()
		return
	}
	k.conns[key] = conn
	k.mu.Unlock()
	k.countUnknown()
}

// scheduleRotation rotates the key after membership settles, rather than on every change.
func (k *call) scheduleRotation() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.rotate != nil {
		k.rotate.Stop()
	}
	k.rotate = time.AfterFunc(keyRotationDebounce, k.rotateKey)
}

func (k *call) rotateKey() {
	if k.ctx.Err() != nil {
		return
	}
	k.mu.Lock()
	k.ownIndex = (k.ownIndex + 1) % 256
	index := k.ownIndex
	k.rotate = time.AfterFunc(keyRotationPeriod, k.rotateKey)
	k.mu.Unlock()
	key := newMediaKey(calls.CallKeyLength)
	_ = k.own.set(index, key)
	go k.shareKey(key, index)
	time.AfterFunc(keyRotationDelay, func() { k.own.use(index) })
}

func (k *call) trackSubscribed(conn *sfuConn, identity string, encrypted, screenAudio bool, muted func() bool, track *webrtc.TrackRemote) {
	if k.encrypted && !encrypted {
		k.log().Warn().Str("identity", identity).Msg("Ignoring an unencrypted stream in an encrypted call")
		return
	}
	ring := k.retainStream(identity, k.encrypted)
	var dec frameDecryptor
	if k.encrypted {
		d, err := lksdk.NewFrameDecryptor(ring, lksdk.CodecOpus, conn.room.SifTrailer())
		if err != nil {
			k.releaseStream(identity)
			k.log().Warn().Err(err).Str("identity", identity).Msg("Failed to create call frame decryptor")
			return
		}
		dec = d
	}
	var (
		s   *remoteStream
		err error
	)
	if screenAudio {
		s, err = newScreenAudioStream(identity, dec)
	} else {
		s, err = newRemoteStream(identity, dec)
	}
	if err != nil {
		k.releaseStream(identity)
		k.log().Warn().Err(err).Str("identity", identity).Msg("Failed to create remote call audio stream")
		return
	}
	if k.encrypted {
		s.onDecrypt = func(err error) {
			// Dispatch off the real-time audio render thread.
			go func() {
				if err != nil {
					k.log().Warn().Err(err).Str("identity", identity).Msg("Failed to decrypt remote call audio frame")
				} else {
					k.log().Info().Str("identity", identity).Msg("Decrypted remote call audio frame")
				}
			}()
		}
	}
	s.ring, s.conn, s.muted = ring, conn, muted
	s.peer.Store(k.peerOf(identity))
	matched := k.isMember(identity, conn.url)
	evt := k.log().Info()
	if !matched {
		evt = k.log().Warn()
	}
	evt.Str("identity", identity).Str("sfu", conn.url).Bool("encrypted", encrypted).Bool("member_matched", matched).Bool("has_key", ring != nil && ring.hasAny()).Msg("Subscribed to remote call audio track")

	s.track = track
	k.installAudio(s)
	go func() {
		defer k.releaseStream(identity)
		defer k.trackUnsubscribed(track)
		var loggedDrop, loggedRecovered bool
		readTrack(track, func(p *rtp.Packet) {
			if k.isMember(identity, conn.url) {
				if loggedDrop && !loggedRecovered {
					loggedRecovered = true
					k.log().Info().Str("identity", identity).Str("sfu", conn.url).Msg("Remote audio participant matched a call member")
					s.peer.Store(k.peerOf(identity))
				}
				s.push(p)
				return
			}
			if !loggedDrop {
				loggedDrop = true
				k.log().Warn().Str("identity", identity).Str("sfu", conn.url).Msg("Dropping remote audio packets: participant does not match any call member")
			}
		})
	}()
}

func (k *call) isMember(identity, connKey string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	m, ok := k.members[identity]
	return ok && k.session.SFUKey(m.SFU) == connKey
}

// peerOf returns the volume of identity's sender, or nil while it matches no member.
func (k *call) peerOf(identity string) *peerGain {
	k.mu.Lock()
	m, ok := k.members[identity]
	k.mu.Unlock()
	if !ok {
		return nil
	}
	return k.ctl.mix.peer(m.UserID)
}

func (k *call) installAudio(s *remoteStream) {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	if k.eng != nil {
		k.log().Info().Msg("Call audio decoder opened")
		k.eng.addStream(s)
	} else {
		s.close()
	}
}
func (k *call) trackUnsubscribed(track *webrtc.TrackRemote) {
	k.removeVideo(func(v *videoFeed) bool { return v.track == track })
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	if k.eng != nil {
		k.eng.removeStream(func(s *remoteStream) bool { return s.track == track })
	}
}

// countUnknown reports SFU participants that have matched no member for unknownGrace.
func (k *call) countUnknown() {
	if k.ctx.Err() != nil {
		return
	}
	ownID := participantIdentity(k.self, k.session.MemberID)
	k.mu.Lock()
	var ids []string
	for _, c := range k.conns {
		for _, identity := range c.identities() {
			if _, ok := k.members[identity]; !ok && identity != ownID {
				ids = append(ids, identity)
			}
		}
	}
	unknown, fresh := k.settledUnknownLocked(ids, time.Now())
	k.mu.Unlock()
	if fresh {
		time.AfterFunc(unknownGrace, k.countUnknown)
	}
	k.ctl.update(func(st *state.ActiveCall) { st.UnknownStreams = unknown })
}

// settledUnknownLocked counts the unknown identities seen for at least unknownGrace,
// and reports whether any is new. The grace covers a member event that arrives after
// its media, and a previous session of this device that the SFU has not dropped yet.
func (k *call) settledUnknownLocked(ids []string, now time.Time) (int, bool) {
	if k.unknownSince == nil {
		k.unknownSince = map[string]time.Time{}
	}
	fresh := false
	for _, id := range ids {
		if _, ok := k.unknownSince[id]; !ok {
			k.unknownSince[id] = now
			fresh = true
		}
	}
	count := 0
	for id, since := range k.unknownSince {
		switch {
		case !slices.Contains(ids, id):
			delete(k.unknownSince, id)
		case now.Sub(since) >= unknownGrace:
			count++
		}
	}
	return count, fresh
}

func (k *call) disconnected(conn *sfuConn) {
	if k.ctx.Err() != nil {
		return
	}
	k.mu.Lock()
	if k.conns[conn.url] != conn {
		k.mu.Unlock()
		return
	}
	delete(k.conns, conn.url)
	publishing := conn == k.publish
	if publishing {
		k.publish = nil
	}
	k.mu.Unlock()
	k.removeVideo(func(v *videoFeed) bool { return v.conn == conn })
	if !publishing {
		return
	}
	k.ctl.update(func(st *state.ActiveCall) { st.Phase = state.CallReconnecting })
	go k.reconnect()
}

// reconnect retries the publishing connection and ends the call if it cannot.
func (k *call) reconnect() {
	deadline := time.Now().Add(reconnectFor)
	for time.Now().Before(deadline) {
		select {
		case <-k.ctx.Done():
			return
		case <-time.After(reconnectEvery):
		}
		if err := k.connectPublish(nil); err == nil {
			k.ctl.update(func(st *state.ActiveCall) { st.Phase = state.CallConnected })
			k.sync()
			return
		}
	}
	defer k.ctl.trackLeave()()
	k.ctl.mu.Lock()
	if k.ctl.call == k {
		k.ctl.call = nil
	}
	k.ctl.mu.Unlock()
	k.teardown(calls.LeaveReasonTransportError)
	k.ctl.update(func(st *state.ActiveCall) { st.Phase, st.Failure = state.CallFailed, state.CallFailureConnection })
}

func (k *call) statusLoop() {
	var lastLocalSpeech time.Time
	t := time.NewTicker(statusInterval)
	defer t.Stop()
	for {
		select {
		case <-k.ctx.Done():
			return
		case <-k.session.SlotClosed:
			k.end(event.RTCLeaveCodeSlotClosed)
			return
		case <-k.session.LoggedOut:
			k.end(event.RTCLeaveCodeLeave)
			return
		case now := <-t.C:
			eng := k.engine()
			if eng == nil {
				continue
			}
			levels := eng.levels()
			k.mu.Lock()
			speaking := map[string]bool{}
			for identity, lvl := range levels {
				if lvl > speakingLevel {
					k.speaking[identity] = now
				}
			}
			for identity, at := range k.speaking {
				m, ok := k.members[identity]
				if !ok || now.Sub(at) > speakingHold {
					delete(k.speaking, identity)
					continue
				}
				speaking[m.MemberID] = true
			}
			k.mu.Unlock()
			local := eng.LocalLevel()
			k.ctl.update(func(st *state.ActiveCall) {
				st.Speaking = speaking
				st.LocalLevel = local
				if st.Muted {
					lastLocalSpeech = time.Time{}
				} else if local > speakingLevel {
					lastLocalSpeech = now
				}
				if now.Sub(lastLocalSpeech) <= speakingHold {
					st.Speaking[k.session.MemberID] = true
				}
			})
		}
	}
}

func (k *call) loggedOut() bool {
	if k.session == nil {
		return false
	}
	select {
	case <-k.session.LoggedOut:
		return true
	default:
		return false
	}
}

// teardown stops the media and leaves the call with reason code.
func (k *call) teardown(code string) {
	defer k.ctl.trackLeave()()
	if k.mesh != nil {
		// Close the full mesh connections while their worker still runs.
		k.svc.SetMeshHandler(nil)
		k.mesh.shutdown(meshLeaveWait)
	}
	k.cancel()
	k.svc.SetCallObserver(nil)
	k.audioMu.Lock()
	if k.voice != nil {
		k.voice.Close()
		k.voice = nil
	}
	if k.eng != nil {
		_ = k.eng.enc.Close()
		k.eng.removeStream(func(*remoteStream) bool { return true })
	}
	k.eng = nil
	cx, device := k.cx, k.audioPrefs.OutputDevice
	k.audioMu.Unlock()
	if k.started.Load() {
		k.playLeaveCue(cx, device)
	}
	k.mu.Lock()
	if k.rotate != nil {
		k.rotate.Stop()
	}
	conns := k.conns
	k.conns = map[string]*sfuConn{}
	k.track = nil
	k.mu.Unlock()
	for _, c := range conns {
		c.close()
	}
	// On logout the account leaves the call itself.
	if k.session == nil || k.loggedOut() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), leaveTimeout)
	defer cancel()
	alone := len(k.svc.CallMembers(k.roomID)) <= 1
	if err := k.svc.LeaveCall(ctx, k.session, code); err != nil {
		k.log().Warn().Err(err).Msg("Failed to leave the call")
	}
	if alone && k.invited {
		if err := k.svc.WithdrawCallInvite(ctx, k.session); err != nil {
			k.log().Debug().Err(err).Msg("Failed to withdraw the call invite")
		}
	}
}
