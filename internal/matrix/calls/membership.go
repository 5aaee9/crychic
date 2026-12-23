// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package calls

import (
	"crychic/internal/config"
	"crychic/internal/hicli"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/rtcwire"

	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mau.fi/util/random"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	// callMemberSticky is the sticky duration MatrixRTC recommends for membership.
	callMemberSticky     = time.Hour
	callMemberRenewEarly = 10 * time.Minute
	// callLeaveDelay is the dead man's switch: the homeserver sends the leave if we stop renewing.
	callLeaveDelay        = 20 * time.Second
	callLeaveRestartEvery = 6 * time.Second
	// callDelegatedLeaveDelay is the delay MSC4195 asks for when the homeserver takes the leave.
	callDelegatedLeaveDelay = time.Hour
	callMemberIDLength      = 20
)

var (
	// ErrCallsNotEnabled means the room has no open call slot and this user may not open one.
	ErrCallsNotEnabled = errors.New("calls are not turned on in this room")
	// ErrAlreadyInCall means this account is already in a call.
	ErrAlreadyInCall = errors.New("already in a call")
	// ErrDirectCallsDisabled means no call server is available and peer-to-peer calls are disallowed for this room.
	ErrDirectCallsDisabled = errors.New("direct calls are disabled for this room")
	// ErrDirectCallRelayUnavailable means relay-only direct calls are enabled, but the homeserver returned no TURN servers.
	ErrDirectCallRelayUnavailable = errors.New("homeserver offers no relay server for direct calls")
)

// RTCUnavailableError says which homeserver features calls are missing.
type RTCUnavailableError struct{ Missing []RTCFeature }

func (e *RTCUnavailableError) Error() string {
	return fmt.Sprintf("this homeserver does not support calls (missing %v)", e.Missing)
}

func (e *RTCUnavailableError) Unwrap() error { return ErrRTCUnsupported }

// CallSFU is a LiveKit SFU and the homeserver that issues tokens for it.
type CallSFU struct {
	URL        string
	ServerName string
}

// callSignaler is the homeserver API a call membership needs, faked in tests.
type callSignaler interface {
	sendMember(ctx context.Context, roomID id.RoomID, content rtcwire.Membership) error
	scheduleLeave(ctx context.Context, roomID id.RoomID, content rtcwire.Membership, delay time.Duration) (id.DelayID, error)
	updateLeave(ctx context.Context, delayID id.DelayID, action event.DelayAction) error
	delegateLeave(ctx context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error
}

// CallSession is this device's membership in a room's call.
type CallSession struct {
	SlotClosed chan struct{}
	closedOnce sync.Once
	// LoggedOut is closed when the account logs out, which ends the call.
	LoggedOut  chan struct{}
	logoutOnce sync.Once
	slot       callSlotState
	RoomID     id.RoomID
	MemberID   string
	UserID     id.UserID
	DeviceID   id.DeviceID
	SFU        CallSFU
	// FullMesh is set when this device publishes over MSC4575 full mesh.
	FullMesh bool
	// FullMeshRelayOnly forces full mesh peer connections through TURN relays.
	FullMeshRelayOnly bool
	// InitialTurn holds TURN credentials prefetched during BeginCall when relay-only is enabled.
	InitialTurn *mautrix.RespTurnServer

	sig callSignaler
	// delayedLeave is whether the homeserver can schedule the leave.
	delayedLeave bool
	maxDelay     time.Duration
	now          func() time.Time

	mu            sync.Mutex
	announced     bool
	video         bool
	intentPending bool
	delayID       id.DelayID
	delegated     bool
	joinedAt      time.Time
	// superseded are this device's earlier member IDs in the slot, left behind by a crash.
	superseded []string
	// pendingToken is the token fetched while choosing a borrowed SFU, used by the first connect.
	pendingToken atomic.Pointer[string]
	stop         chan struct{}
	done         chan struct{}
}

// Leave reason codes from MatrixRTC and MSC4196.
const (
	LeaveReasonLeave          = "leave"
	LeaveReasonDelayedLeave   = "delayed_leave"
	LeaveReasonSlotClosed     = "slot_closed"
	LeaveReasonTransportError = "transport_error"
	LeaveReasonMediaError     = "media_error"
)

func (c *CallSession) joinContent() rtcwire.Membership {
	m := rtcwire.Join(c.slot.id, c.MemberID, c.DeviceID, c.SFU.URL, c.SFU.ServerName, c.FullMesh)
	if c.video {
		m.Application.Intent = rtcwire.IntentVideo
	}
	return m
}

// SetVideoIntent updates the existing sticky membership without rearming its delayed leave.
func (c *CallSession) SetVideoIntent(ctx context.Context, on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stop == nil || c.video == on {
		return nil
	}
	c.video = on
	c.intentPending = true
	if err := c.sig.sendMember(ctx, c.RoomID, c.joinContent()); err != nil {
		return err
	}
	c.intentPending = false
	c.joinedAt = c.now()
	return nil
}

func (c *CallSession) leaveContent(code string) rtcwire.Membership {
	return rtcwire.Leave(c.slot.id, c.MemberID, code)
}

// armLeave schedules the delayed leave, handing it to the homeserver when it
// can. Without delayed events there is none, and a crashed device stays in
// the call until its membership stops being sticky.
func (c *CallSession) armLeave(ctx context.Context) error {
	if !c.delayedLeave {
		return nil
	}
	if c.SFU.URL != "" && c.SFU.ServerName == "" {
		delay := callDelegatedLeaveDelay
		if c.maxDelay > 0 {
			delay = min(delay, c.maxDelay)
		}
		delayID, err := c.sig.scheduleLeave(ctx, c.RoomID, c.leaveContent(LeaveReasonDelayedLeave), delay)
		if err != nil {
			return err
		}
		err = c.sig.delegateLeave(ctx, &mautrix.ReqRTCLivekitDelegateDelayedLeave{URL: c.SFU.URL, RoomID: c.RoomID, SlotID: c.slot.id, MemberID: c.MemberID, DelayID: delayID})
		if err == nil {
			c.delayID, c.delegated = delayID, true
			return nil
		}
		_ = c.sig.updateLeave(ctx, delayID, event.DelayActionCancel)
	}
	delay := callLeaveDelay
	if c.maxDelay > 0 {
		delay = min(delay, c.maxDelay)
	}
	delayID, err := c.sig.scheduleLeave(ctx, c.RoomID, c.leaveContent(LeaveReasonDelayedLeave), delay)
	if err != nil {
		return err
	}
	c.delayID, c.delegated = delayID, false
	return nil
}

// Announce arms the delayed leave before sending the membership, so a crash still ends the call for us.
func (c *CallSession) Announce(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.LoggedOut:
		return context.Canceled
	default:
	}
	if err := c.announceLocked(ctx); err != nil {
		return err
	}
	c.stop, c.done = make(chan struct{}), make(chan struct{})
	go c.keepAlive(c.stop, c.done)
	return nil
}

func (c *CallSession) announceLocked(ctx context.Context) error {
	if err := c.armLeave(ctx); err != nil {
		return fmt.Errorf("failed to schedule leaving the call: %w", err)
	}
	if err := c.sig.sendMember(ctx, c.RoomID, c.joinContent()); err != nil {
		_ = c.sig.updateLeave(ctx, c.delayID, event.DelayActionCancel)
		c.delayID = ""
		return err
	}
	c.joinedAt = c.now()
	c.announced = true
	c.leaveSupersededLocked(ctx)
	return nil
}

// leaveSupersededLocked ends this device's earlier memberships, keeping the ones that failed for the next tick.
func (c *CallSession) leaveSupersededLocked(ctx context.Context) {
	c.superseded = slices.DeleteFunc(c.superseded, func(memberID string) bool {
		return c.sig.sendMember(ctx, c.RoomID, rtcwire.Leave(c.slot.id, memberID, LeaveReasonDelayedLeave)) == nil
	})
}

func (c *CallSession) keepAlive(stop, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(callLeaveRestartEvery)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), callTickTimeout)
		c.mu.Lock()
		c.tickLocked(ctx)
		c.mu.Unlock()
		cancel()
	}
}

// tickLocked restarts the delayed leave unless the homeserver does, and renews membership.
func (c *CallSession) tickLocked(ctx context.Context) {
	if !c.delegated && c.delayID != "" {
		err := c.sig.updateLeave(ctx, c.delayID, event.DelayActionRestart)
		if errors.Is(err, delayed.ErrNotFound) || errors.Is(err, delayed.ErrFinalised) {
			_ = c.announceLocked(ctx)
			return
		}
	}
	c.leaveSupersededLocked(ctx)
	if c.intentPending || c.now().Sub(c.joinedAt) >= callMemberSticky-callMemberRenewEarly {
		if c.sig.sendMember(ctx, c.RoomID, c.joinContent()) == nil {
			c.intentPending = false
			c.joinedAt = c.now()
		}
	}
}

// Leave sends the leave with reason code and cancels the delayed leave.
func (c *CallSession) Leave(ctx context.Context, code string) error {
	c.mu.Lock()
	stop, done := c.stop, c.done
	c.stop = nil
	c.mu.Unlock()
	if stop != nil {
		close(stop)
		<-done
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.announced {
		return nil
	}
	c.announced = false
	err := c.sig.sendMember(ctx, c.RoomID, c.leaveContent(code))
	if c.delayID != "" {
		if err != nil {
			// The explicit leave failed, so let the scheduled one go out now.
			err = errors.Join(err, c.sig.updateLeave(ctx, c.delayID, event.DelayActionSend))
		} else {
			// A leave that is already gone needs no cancelling.
			_ = c.sig.updateLeave(ctx, c.delayID, event.DelayActionCancel)
		}
		c.delayID = ""
	}
	return err
}

// CallRoute chooses how a single call connects, overriding account defaults when set.
type CallRoute uint8

const (
	CallRouteDefault CallRoute = iota
	// CallRouteServer forces connecting through a call server (SFU) only.
	CallRouteServer
	// CallRouteDirect forces a direct peer-to-peer full mesh connection.
	CallRouteDirect
	// CallRouteRelayed forces a peer-to-peer full mesh connection through TURN relays.
	CallRouteRelayed
)

// BeginCall opens the call slot when the user may, and returns this device's session.
func (s *Calls) BeginCall(ctx context.Context, roomID id.RoomID) (*CallSession, error) {
	return s.BeginCallWithRoute(ctx, roomID, CallRouteDefault)
}

// BeginCallWithRoute opens the call slot using route to override the default transport policy.
func (s *Calls) BeginCallWithRoute(ctx context.Context, roomID id.RoomID, route CallRoute) (*CallSession, error) {
	sup := s.RTCSupport()
	if !sup.Available() {
		return nil, &RTCUnavailableError{Missing: sup.Missing}
	}
	s.callMu.Lock()
	busy := s.call != nil
	s.callMu.Unlock()
	if busy {
		return nil, ErrAlreadyInCall
	}
	encrypted := s.RoomIsEncrypted(roomID)
	evts, err := s.sticky.Events(ctx, roomID)
	if err != nil {
		return nil, err
	}
	slot, members := s.roomCallSlot(ctx, roomID, encrypted, evts)
	if slot.exists && !slot.open {
		return nil, ErrCallsNotEnabled
	}

	var (
		sfu               CallSFU
		sfuCandidates     []CallSFU
		fullMesh          bool
		fullMeshRelayOnly bool
		initialTurn       *mautrix.RespTurnServer
	)
	directPrefs := s.directCallPrefs()
	isDM := s.RoomDMUser(roomID) != ""
	allowDirect := directPrefs.AllowsRoom(isDM)
	relayOnly := directPrefs.RelayOnly
	switch route {
	case CallRouteServer:
		allowDirect = false
	case CallRouteDirect:
		allowDirect = true
		relayOnly = false
	case CallRouteRelayed:
		allowDirect = true
		relayOnly = true
	}
	requireTurn := func() error {
		if !relayOnly {
			return nil
		}
		turnResp, turnErr := s.TurnServers(ctx)
		if turnErr != nil || turnResp == nil || len(turnResp.URIs) == 0 {
			s.log.Warn().Err(turnErr).Stringer("room_id", roomID).Msg("Relay-only direct calls enabled, but homeserver returned no TURN servers")
			return ErrDirectCallRelayUnavailable
		}
		initialTurn = turnResp
		fullMeshRelayOnly = true
		return nil
	}
	forceDirect := route == CallRouteDirect || route == CallRouteRelayed
	meshOnlyCall := route != CallRouteServer && allowDirect && allMembersMeshOnly(members)
	if forceDirect || meshOnlyCall || (allowDirect && directPrefs.PreferDirect && !hasSFUOnlyMember(members)) {
		if err := requireTurn(); err != nil {
			return nil, err
		}
		s.log.Info().Stringer("room_id", roomID).Str("slot_id", slot.id).Bool("slot_exists", slot.exists).Int("members", len(members)).Bool("relay_only", fullMeshRelayOnly).Msg("Joining call over full mesh only")
		fullMesh = true
	} else {
		sfuCandidates, err = s.callSFUCandidates(ctx, members)
		if len(sfuCandidates) > 0 {
			sfu = sfuCandidates[0]
		}
		if errors.Is(err, ErrNoRTCTransport) {
			if route == CallRouteServer {
				return nil, ErrNoRTCTransport
			}
			if !allowDirect {
				return nil, ErrDirectCallsDisabled
			}
			if err := requireTurn(); err != nil {
				return nil, err
			}
			// MSC4575 needs no call server: publish only over full mesh.
			s.log.Info().Stringer("room_id", roomID).Str("slot_id", slot.id).Bool("slot_exists", slot.exists).Int("members", len(members)).Bool("relay_only", fullMeshRelayOnly).Msg("No call server, joining over full mesh only")
			sfu, err = CallSFU{}, nil
			fullMesh = true
		} else if err == nil && allowDirect {
			dmPeerMeshOnly := isDM && hasMeshOnlyMember(members)
			if dmPeerMeshOnly {
				if err := requireTurn(); err != nil {
					return nil, err
				}
				fullMesh = true
			} else if directPrefs.AllowAlongside || directPrefs.PreferDirect {
				if relayOnly {
					turnResp, turnErr := s.TurnServers(ctx)
					if turnErr != nil || turnResp == nil || len(turnResp.URIs) == 0 {
						s.log.Info().Err(turnErr).Stringer("room_id", roomID).Msg("Skipping full mesh alongside SFU: relay-only enabled but homeserver returned no TURN servers")
					} else {
						fullMesh = true
						fullMeshRelayOnly = true
						initialTurn = turnResp
					}
				} else {
					fullMesh = true
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	if !slot.open {
		slot = callSlotState{id: rtcwire.SpecSlot, eventType: rtcwire.Stable.Slot, exists: true, open: true}
		if err := s.openCallSlot(ctx, roomID, encrypted); err != nil {
			return nil, err
		}
	}

	memberID := random.String(callMemberIDLength)
	var borrowedToken string
	if sfu.ServerName != "" {
		sfu, borrowedToken, err = firstUsableSFU(ctx, sfuCandidates, func(cand CallSFU) (string, error) {
			token, err := s.LiveKitToken(ctx, &mautrix.ReqRTCLivekitGetToken{ServerName: cand.ServerName, URL: cand.URL, RoomID: roomID, SlotID: slot.id, MemberID: memberID})
			if err != nil {
				s.log.Warn().Err(err).Str("sfu", cand.URL).Str("server_name", cand.ServerName).Msg("Homeserver refused a token for a borrowed call server")
			}
			return token, err
		})
		if err != nil {
			return nil, &CallTokenError{Issuer: s.SelfUserID().Homeserver(), Err: err}
		}
	}

	c := &CallSession{
		SlotClosed:        make(chan struct{}),
		LoggedOut:         make(chan struct{}),
		slot:              slot,
		RoomID:            roomID,
		MemberID:          memberID,
		UserID:            s.SelfUserID(),
		DeviceID:          s.client().Client.DeviceID,
		SFU:               sfu,
		FullMesh:          fullMesh,
		FullMeshRelayOnly: fullMeshRelayOnly,
		InitialTurn:       initialTurn,

		superseded:   s.ownDeviceMembers(ctx, roomID, members),
		delayedLeave: sup.Delayed.Available(),
		maxDelay:     sup.Delayed.MaxDelay,
		now:          time.Now,
	}
	if borrowedToken != "" {
		c.pendingToken.Store(&borrowedToken)
	}
	c.sig = serviceSignaler{s: s, client: s.client(), delayed: sup.Delayed.API}
	s.callMu.Lock()
	defer s.callMu.Unlock()
	if s.call != nil {
		return nil, ErrAlreadyInCall
	}
	s.call = c
	return c, nil
}

// EndCall leaves the call this account is in, if any.
func (s *Calls) EndCall(ctx context.Context, code string) error {
	s.callMu.Lock()
	c := s.call
	s.callMu.Unlock()
	if c == nil {
		return nil
	}
	return s.LeaveCall(ctx, c, code)
}

// LeaveCall leaves c; a newer session that replaced it is left alone.
func (s *Calls) LeaveCall(ctx context.Context, c *CallSession, code string) error {
	s.callMu.Lock()
	if s.call == c {
		s.call = nil
	}
	s.callMu.Unlock()
	return c.Leave(ctx, code)
}

const callLeaveOnExitTimeout = 3 * time.Second

// callTickTimeout bounds one renewal, so leaving never waits on a stalled request.
const callTickTimeout = 10 * time.Second

// LeaveOnExit leaves the call before the client stops, which needs the network.
func (s *Calls) LeaveOnExit() {
	ctx, cancel := context.WithTimeout(context.Background(), callLeaveOnExitTimeout)
	defer cancel()
	if err := s.EndCall(ctx, LeaveReasonLeave); err != nil {
		s.log.Warn().Err(err).Msg("Failed to leave the call on exit")
	}
}

// LeaveOnLogout ends the call before the account's token goes. Unlike
// LeaveOnExit it also tells whoever runs the call's media, and it returns in
// time even when an earlier request of the call is stalled.
func (s *Calls) LeaveOnLogout() {
	c := s.ActiveCall()
	if c == nil {
		return
	}
	c.logoutOnce.Do(func() { close(c.LoggedOut) })
	left := make(chan struct{})
	go func() {
		defer close(left)
		s.LeaveOnExit()
	}()
	select {
	case <-left:
	case <-time.After(callLeaveOnExitTimeout):
	}
}

func hasSFUOnlyMember(members []rtcMember) bool {
	for _, m := range members {
		_, hasLK := m.Content.LiveKitTransport()
		_, hasMesh := m.Content.FullMeshDevice()
		if hasLK && !hasMesh {
			return true
		}
	}
	return false
}

func allMembersMeshOnly(members []rtcMember) bool {
	if len(members) == 0 {
		return false
	}
	for _, m := range members {
		_, hasLK := m.Content.LiveKitTransport()
		_, hasMesh := m.Content.FullMeshDevice()
		if !hasMesh || hasLK {
			return false
		}
	}
	return true
}

func hasMeshOnlyMember(members []rtcMember) bool {
	for _, m := range members {
		_, hasLK := m.Content.LiveKitTransport()
		_, hasMesh := m.Content.FullMeshDevice()
		if hasMesh && !hasLK {
			return true
		}
	}
	return false
}

func (s *Calls) directCallPrefs() config.DirectCallPrefs {
	prefs := s.prefs()
	if prefs == nil {
		return config.DirectCallPrefs{}
	}
	return prefs.Get().DirectCalls
}

// ActiveCall returns the call this account is in, or nil.
func (s *Calls) ActiveCall() *CallSession {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	return s.call
}

// CanEnableCalls reports whether the user may turn calls on in roomID.
func (s *Calls) CanEnableCalls(ctx context.Context, roomID id.RoomID) bool {
	return s.rooms.CanSend(ctx, roomID, s.SelfUserID(), event.Type{Type: rtcwire.Stable.Slot, Class: event.StateEventType})
}

func (s *Calls) openCallSlot(ctx context.Context, roomID id.RoomID, encrypted bool) error {
	types := rtcwire.Stable
	slotType := event.Type{Type: types.Slot, Class: event.StateEventType}
	if !s.rooms.CanSend(ctx, roomID, s.SelfUserID(), slotType) {
		return ErrCallsNotEnabled
	}
	content := rtcwire.Slot{Status: rtcwire.SlotOpen, Application: &rtcwire.Application{Type: rtcwire.ApplicationCall}}
	if encrypted {
		content.Encryption = &rtcwire.SlotEncryption{Type: types.PerMember}
	}
	_, err := s.client().Client.SendStateEvent(ctx, roomID, slotType, rtcwire.SpecSlot, &content)
	return err
}

// callSFUCandidates returns the homeserver's own SFU, else every distinct SFU
// the members publish on, which MSC4195 lets this device borrow.
func (s *Calls) callSFUCandidates(ctx context.Context, members []rtcMember) ([]CallSFU, error) {
	transports, err := s.RTCTransports(ctx)
	if err == nil {
		return []CallSFU{{URL: transports[0]}}, nil
	}
	if !errors.Is(err, ErrNoRTCTransport) {
		return nil, err
	}
	var out []CallSFU
	seen := map[string]bool{}
	for _, m := range members {
		t, ok := m.Content.LiveKitTransport()
		if !ok {
			continue
		}
		sfu := memberSFU(m.Event.Sender, t)
		if key := strings.TrimRight(sfu.URL, "/"); !seen[key] {
			seen[key] = true
			out = append(out, sfu)
		}
	}
	if len(out) == 0 {
		return nil, ErrNoRTCTransport
	}
	return out, nil
}

// firstUsableSFU returns the first borrowed SFU whose homeserver issues a token,
// since a remote homeserver may refuse to let other servers' users publish.
func firstUsableSFU(ctx context.Context, cands []CallSFU, token func(CallSFU) (string, error)) (CallSFU, string, error) {
	var errs []error
	for _, cand := range cands {
		t, err := token(cand)
		if err == nil {
			return cand, t, nil
		}
		if ctx.Err() != nil {
			return CallSFU{}, "", err
		}
		errs = append(errs, err)
	}
	return CallSFU{}, "", errors.Join(errs...)
}

// memberSFU is the SFU a member publishes on and the homeserver that issues its tokens.
func memberSFU(sender id.UserID, t rtcwire.PublishedTransport) CallSFU {
	server := t.ServerName
	if server == "" {
		server = sender.Homeserver()
	}
	return CallSFU{URL: t.URL, ServerName: server}
}

// HasSFU reports whether this device publishes on a LiveKit SFU.
func (c *CallSession) HasSFU() bool { return c.SFU.URL != "" }

// SFUKey identifies an SFU by its URL.
func (c *CallSession) SFUKey(sfu CallSFU) string { return strings.TrimRight(sfu.URL, "/") }

// CallTokenError is a failed request for a call server token.
type CallTokenError struct {
	// Issuer is the homeserver asked for the token.
	Issuer string
	Err    error
}

func (e *CallTokenError) Error() string { return "call token from " + e.Issuer + ": " + e.Err.Error() }
func (e *CallTokenError) Unwrap() error { return e.Err }

// CallToken asks the homeserver for a LiveKit token for sfu.
func (s *Calls) CallToken(ctx context.Context, c *CallSession, sfu CallSFU) (string, error) {
	if sfu == c.SFU {
		if t := c.pendingToken.Swap(nil); t != nil {
			return *t, nil
		}
	}
	server := sfu.ServerName
	if server == c.UserID.Homeserver() {
		server = ""
	}
	token, err := s.LiveKitToken(ctx, &mautrix.ReqRTCLivekitGetToken{ServerName: server, URL: sfu.URL, RoomID: c.RoomID, SlotID: c.slot.id, MemberID: c.MemberID})
	if err != nil {
		return "", &CallTokenError{Issuer: c.UserID.Homeserver(), Err: err}
	}
	return token, nil
}

type serviceSignaler struct {
	s *Calls
	// client is the one the call began with. Logout replaces the current one
	// with a client that has no homeserver to send to.
	client  *hicli.HiClient
	delayed delayed.API
}

func (g serviceSignaler) sendMember(ctx context.Context, roomID id.RoomID, content rtcwire.Membership) error {
	_, err := g.s.sticky.Send(ctx, roomID, rtcwire.Stable.Member, &content, callMemberSticky)
	return err
}

func (g serviceSignaler) scheduleLeave(ctx context.Context, roomID id.RoomID, content rtcwire.Membership, delay time.Duration) (id.DelayID, error) {
	evtType, payload, err := g.client.EncryptForRoom(ctx, roomID, event.Type{Type: rtcwire.Stable.Member, Class: event.MessageEventType}, &content)
	if err != nil {
		return "", err
	}
	txnID := "crychic-rtc-" + g.client.Client.TxnID()
	return delayed.Schedule(ctx, g.client.Client, g.delayed, roomID, evtType, payload, delay, callMemberSticky, txnID)
}

func (g serviceSignaler) updateLeave(ctx context.Context, delayID id.DelayID, action event.DelayAction) error {
	return delayed.Update(ctx, g.client.Client, g.delayed, delayID, action)
}

func (g serviceSignaler) delegateLeave(ctx context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	_, err := g.client.API.RTCLivekitDelegateDelayedLeave(ctx, req)
	return err
}

// ownDeviceMembers lists the member IDs this device already holds in members.
func (s *Calls) ownDeviceMembers(ctx context.Context, roomID id.RoomID, members []rtcMember) []string {
	return deviceMembers(members, s.SelfUserID(), s.client().Client.DeviceID, func(m rtcMember) bool {
		// Only encrypted members reach here, so crypto is loaded.
		return s.memberSenderKey(ctx, roomID, m) == s.client().Crypto.OwnIdentity().IdentityKey
	})
}

// deviceMembers identifies a device by its Megolm sender key in encrypted
// rooms, and by the device it claims otherwise.
func deviceMembers(members []rtcMember, user id.UserID, device id.DeviceID, sentByDevice func(rtcMember) bool) []string {
	var out []string
	for _, m := range members {
		if m.Event.Sender != user {
			continue
		}
		var same bool
		if m.Event.MegolmSessionID != "" {
			same = sentByDevice(m)
		} else {
			same = device != "" && eventDevice(m.Content) == device
		}
		if same {
			out = append(out, m.Content.Member.ID)
		}
	}
	return out
}
