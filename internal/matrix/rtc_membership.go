// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"crychic/internal/config"
	"crychic/internal/matrix/rtcwire"

	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	ServiceURL string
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
	legacyServices     []string
	publishURL         string
	roomFocusSelection string
	memberEvent        id.EventID
	SlotClosed         chan struct{}
	closedOnce         sync.Once
	slot               callSlotState
	RoomID             id.RoomID
	MemberID           string
	UserID             id.UserID
	DeviceID           id.DeviceID
	SFU                CallSFU
	// FullMesh is set when this device publishes over MSC4575 full mesh.
	FullMesh bool
	// FullMeshRelayOnly forces full mesh peer connections through TURN relays.
	FullMeshRelayOnly bool
	// InitialTurn holds TURN credentials prefetched during BeginCall when relay-only is enabled.
	InitialTurn *mautrix.RespTurnServer

	sig      callSignaler
	maxDelay time.Duration
	now      func() time.Time

	mu        sync.Mutex
	announced bool
	delayID   id.DelayID
	delegated bool
	joinedAt  time.Time
	stop      chan struct{}
	done      chan struct{}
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
	return rtcwire.Join(c.slot.id, c.MemberID, c.UserID, c.DeviceID, c.SFU.URL, c.SFU.ServerName, c.FullMesh)
}
func (c *CallSession) leaveContent(code string) rtcwire.Membership {
	return rtcwire.Leave(c.slot.id, c.MemberID, code)
}

// armLeave schedules the delayed leave, handing it to the homeserver when it can.
func (c *CallSession) armLeave(ctx context.Context) error {
	if !c.UsesRoomState() && c.SFU.URL != "" && c.SFU.ServerName == "" {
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
	return nil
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
		if errors.Is(err, ErrDelayedEventNotFound) || errors.Is(err, ErrDelayedEventFinalised) {
			_ = c.announceLocked(ctx)
			return
		}
	}
	if c.now().Sub(c.joinedAt) >= callMemberSticky-callMemberRenewEarly {
		if c.sig.sendMember(ctx, c.RoomID, c.joinContent()) == nil {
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
func (s *Service) BeginCall(ctx context.Context, roomID id.RoomID) (*CallSession, error) {
	return s.BeginCallWithRoute(ctx, roomID, CallRouteDefault)
}

// BeginCallWithRoute opens the call slot using route to override the default transport policy.
func (s *Service) BeginCallWithRoute(ctx context.Context, roomID id.RoomID, route CallRoute) (*CallSession, error) {
	sup := s.RTCSupport()
	if !sup.Delayed.Available() {
		return nil, &RTCUnavailableError{Missing: sup.Missing}
	}
	s.callMu.Lock()
	busy := s.call != nil
	s.callMu.Unlock()
	if busy {
		return nil, ErrAlreadyInCall
	}
	s.backfillCallMemberships(ctx, roomID)
	encrypted := s.roomIsEncrypted(roomID)
	evts, err := s.StickyEvents(ctx, roomID)
	if err != nil {
		return nil, err
	}
	slot, members := s.roomCallSlot(ctx, roomID, encrypted, evts)
	if slot.exists && !slot.open {
		return nil, ErrCallsNotEnabled
	}
	if !sup.Available() && len(members) == 0 {
		slot = roomStateSlot()
	}
	// compat(msc4354): without sticky events, this device can still join a
	// sticky call by sending plain memberships, which Crychic peers accept.
	joinsWithoutSticky := slices.Equal(sup.Missing, []RTCFeature{RTCFeatureStickyEvents})
	if !sup.Available() && !joinsWithoutSticky && slot.eventType != rtcwire.RoomStateEvent {
		return nil, &RTCUnavailableError{Missing: sup.Missing}
	}

	var (
		sfu               CallSFU
		ownServices       []string
		focusSelection    string
		haveOwnServices   bool
		ownServicesErr    error
		fullMesh          bool
		fullMeshRelayOnly bool
		initialTurn       *mautrix.RespTurnServer
	)
	if slot.eventType != rtcwire.RoomStateEvent {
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
			sfu, err = s.pickCallSFU(ctx, members)
			if errors.Is(err, ErrNoRTCTransport) && len(members) == 0 {
				ownServices, ownServicesErr = s.legacyServices(ctx)
				haveOwnServices = true
				if len(ownServices) > 0 {
					slot = roomStateSlot()
					err = nil
				}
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
			} else if err == nil && slot.eventType != rtcwire.RoomStateEvent && allowDirect {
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
	}
	if slot.eventType == rtcwire.RoomStateEvent {
		if !haveOwnServices {
			ownServices, ownServicesErr = s.legacyServices(ctx)
		}
		var ownMedia []string
		if sup.API != RTCUnsupported {
			ownMedia, _ = s.RTCTransports(ctx)
		}
		focusSelection = rtcwire.FocusSelectionMultiSFU
		selfHS := s.selfUserID().Homeserver()
		if len(members) > 0 {
			t, ok := members[0].Content.LiveKitTransport()
			if !ok {
				return nil, errors.New("call member has no media transport")
			}
			peerSFU := memberSFU(members[0].Event.Sender, t)
			peerHasService := validLegacyURL(t.LegacyURL, "https")
			peerHasMedia := validMediaURL(t.URL, peerSFU.ServerName == "" || peerSFU.ServerName == selfHS)
			if !members[0].RoomStateMultiSFU {
				// oldest_membership requires every peer to publish on the oldest member's SFU.
				focusSelection = rtcwire.FocusSelectionOldest
				if !peerHasService && !peerHasMedia {
					return nil, errRemoteCallService
				}
				sfu = peerSFU
			} else if peerHasService && slices.Contains(ownServices, t.LegacyURL) {
				sfu = CallSFU{ServiceURL: t.LegacyURL, URL: t.URL}
			} else if !peerHasService && peerHasMedia && len(ownMedia) > 0 {
				sfu = CallSFU{URL: ownMedia[0]}
			} else if len(ownServices) > 0 {
				sfu = CallSFU{ServiceURL: ownServices[0]}
			} else if len(ownMedia) > 0 {
				sfu = CallSFU{URL: ownMedia[0]}
			} else if peerHasService || peerHasMedia {
				sfu = peerSFU
			} else {
				s.log.Warn().Stringer("room_id", roomID).Int("members", len(members)).Int("own_services", len(ownServices)).Int("own_media", len(ownMedia)).Msg("No call transport available for room-state call")
				return nil, cmp.Or(ownServicesErr, ErrNoRTCTransport)
			}
		} else {
			switch {
			case len(ownServices) > 0:
				sfu = CallSFU{ServiceURL: ownServices[0]}
			case len(ownMedia) > 0:
				sfu = CallSFU{URL: ownMedia[0]}
			default:
				s.log.Warn().Stringer("room_id", roomID).Int("own_services", len(ownServices)).Int("own_media", len(ownMedia)).Msg("No call transport available for new room-state call")
				return nil, cmp.Or(ownServicesErr, ErrNoRTCTransport)
			}
		}
	} else if !slot.open {
		slot = callSlotState{id: rtcwire.ElementSlot, eventType: rtcwire.Unstable.Slot, exists: true, open: true}
		if err := s.openCallSlot(ctx, roomID, encrypted); err != nil {
			return nil, err
		}
	}

	c := &CallSession{
		legacyServices:     ownServices,
		roomFocusSelection: focusSelection,
		SlotClosed:         make(chan struct{}),
		slot:               slot,
		RoomID:             roomID,
		MemberID:           random.String(callMemberIDLength),
		UserID:             s.selfUserID(),
		DeviceID:           s.client.Client.DeviceID,
		SFU:                sfu,
		FullMesh:           fullMesh,
		FullMeshRelayOnly:  fullMeshRelayOnly,
		InitialTurn:        initialTurn,

		maxDelay: sup.Delayed.MaxDelay,
		now:      time.Now,
	}
	if c.UsesRoomState() {
		c.MemberID = rtcwire.Identity(string(c.UserID), string(c.DeviceID))
		c.sig = newRoomSignaler(s, c, sup.Delayed.API)
	} else {
		memberType := rtcwire.Stable.Member
		if len(members) > 0 {
			memberType = rtcwire.MemberType(members[0].Event.Type)
		}
		c.sig = serviceSignaler{s: s, memberType: memberType, delayed: sup.Delayed.API, session: c}
	}
	s.callMu.Lock()
	defer s.callMu.Unlock()
	if s.call != nil {
		return nil, ErrAlreadyInCall
	}
	s.call = c
	return c, nil
}

// EndCall leaves the call this account is in, if any.
func (s *Service) EndCall(ctx context.Context, code string) error {
	s.callMu.Lock()
	c := s.call
	s.callMu.Unlock()
	if c == nil {
		return nil
	}
	return s.LeaveCall(ctx, c, code)
}

// LeaveCall leaves c; a newer session that replaced it is left alone.
func (s *Service) LeaveCall(ctx context.Context, c *CallSession, code string) error {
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

func (s *Service) leaveCallOnExit() {
	ctx, cancel := context.WithTimeout(context.Background(), callLeaveOnExitTimeout)
	defer cancel()
	if err := s.EndCall(ctx, LeaveReasonLeave); err != nil {
		s.log.Warn().Err(err).Msg("Failed to leave the call on exit")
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

func (s *Service) directCallPrefs() config.DirectCallPrefs {
	if s.prefs == nil {
		return config.DirectCallPrefs{}
	}
	return s.prefs.Get().DirectCalls
}

// ActiveCall returns the call this account is in, or nil.
func (s *Service) ActiveCall() *CallSession {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	return s.call
}

// CanEnableCalls reports whether the user may turn calls on in roomID.
func (s *Service) CanEnableCalls(ctx context.Context, roomID id.RoomID) bool {
	return s.canSendState(ctx, roomID, event.Type{Type: rtcwire.Unstable.Slot, Class: event.StateEventType})
}

func (s *Service) openCallSlot(ctx context.Context, roomID id.RoomID, encrypted bool) error {
	types := rtcwire.Unstable
	slotType := event.Type{Type: types.Slot, Class: event.StateEventType}
	if !s.canSendState(ctx, roomID, slotType) {
		return ErrCallsNotEnabled
	}
	content := rtcwire.Slot{Status: rtcwire.SlotOpen, Application: &rtcwire.Application{Type: rtcwire.ApplicationCall}}
	if encrypted {
		content.Encryption = &rtcwire.SlotEncryption{Type: types.PerMember}
	}
	_, err := s.client.Client.SendStateEvent(ctx, roomID, slotType, rtcwire.ElementSlot, &content)
	return err
}

// pickCallSFU prefers the homeserver's own SFU, else the first one offered.
func (s *Service) pickCallSFU(ctx context.Context, members []rtcMember) (CallSFU, error) {
	transports, err := s.RTCTransports(ctx)
	if err == nil {
		return CallSFU{URL: transports[0]}, nil
	}
	if !errors.Is(err, ErrNoRTCTransport) {
		return CallSFU{}, err
	}
	for _, m := range members {
		if t, ok := m.Content.LiveKitTransport(); ok {
			return memberSFU(m.Event.Sender, t), nil
		}
	}
	return CallSFU{}, ErrNoRTCTransport
}

// memberSFU is the SFU a member publishes on and the homeserver that issues its tokens.
func memberSFU(sender id.UserID, t rtcwire.PublishedTransport) CallSFU {
	server := t.ServerName
	if server == "" {
		server = sender.Homeserver()
	}
	return CallSFU{URL: t.URL, ServiceURL: t.LegacyURL, ServerName: server}
}

func (c *CallSession) UsesRoomState() bool { return c.slot.eventType == rtcwire.RoomStateEvent }

// HasSFU reports whether this device publishes on a LiveKit SFU.
func (c *CallSession) HasSFU() bool { return c.SFU.URL != "" || c.SFU.ServiceURL != "" }

// SFUKey identifies an SFU target using the endpoint this session authenticates against.
func (c *CallSession) SFUKey(sfu CallSFU) string {
	if c.UsesRoomState() {
		return strings.TrimRight(cmp.Or(sfu.ServiceURL, sfu.URL), "/")
	}
	return strings.TrimRight(cmp.Or(sfu.URL, sfu.ServiceURL), "/")
}

var errRemoteCallService = errors.New("remote call service has no usable LiveKit endpoint")

// trustedCallServices lists legacy HTTPS JWT services trusted for this call:
// own account discovery plus services advertised by currently joined call members.
func (s *Service) trustedCallServices(c *CallSession) []string {
	trusted := make([]string, 0, len(c.legacyServices)+1)
	add := func(raw string) {
		if validLegacyURL(raw, "https") && !slices.Contains(trusted, raw) {
			trusted = append(trusted, raw)
		}
	}
	for _, raw := range c.legacyServices {
		add(raw)
	}
	add(c.SFU.ServiceURL)
	for _, m := range s.rtc.get(c.RoomID) {
		if c.UsesRoomState() && m.Event.Type != rtcwire.RoomStateEvent {
			continue
		}
		if t, ok := m.Content.LiveKitTransport(); ok {
			add(t.LegacyURL)
		}
	}
	return trusted
}

func validMediaURL(raw string, allowPlainWS bool) bool {
	return validLegacyURL(raw, "wss") || allowPlainWS && validLegacyURL(raw, "ws")
}

// CallToken returns the connection endpoint separately from the advertised service.
func (s *Service) CallToken(ctx context.Context, c *CallSession, sfu CallSFU) (string, string, error) {
	slot := c.slot.id
	server := sfu.ServerName
	if server == c.UserID.Homeserver() {
		server = ""
	}
	if c.UsesRoomState() {
		if sfu.ServiceURL != "" {
			publicOnly := !slices.Contains(c.legacyServices, sfu.ServiceURL)
			endpoint, token, err := s.LegacyLiveKitToken(ctx, c.RoomID, sfu.ServiceURL, s.trustedCallServices(c), publicOnly)
			if err != nil {
				return "", "", err
			}
			if c.SFUKey(sfu) == c.SFUKey(c.SFU) {
				c.mu.Lock()
				c.publishURL = endpoint
				c.mu.Unlock()
			}
			return endpoint, token, nil
		}
		if !validMediaURL(sfu.URL, server == "") {
			return "", "", errRemoteCallService
		}
		slot = rtcwire.ElementSlot
	} else if sfu.URL == "" && sfu.ServiceURL != "" {
		publicOnly := !slices.Contains(c.legacyServices, sfu.ServiceURL)
		return s.LegacyLiveKitToken(ctx, c.RoomID, sfu.ServiceURL, s.trustedCallServices(c), publicOnly)
	}
	token, err := s.LiveKitToken(ctx, &mautrix.ReqRTCLivekitGetToken{ServerName: server, URL: sfu.URL, RoomID: c.RoomID, SlotID: slot, MemberID: c.MemberID})
	if err == nil && c.UsesRoomState() && c.SFUKey(sfu) == c.SFUKey(c.SFU) {
		c.mu.Lock()
		c.publishURL = sfu.URL
		c.mu.Unlock()
	}
	return sfu.URL, token, err
}

type serviceSignaler struct {
	session    *CallSession
	memberType string
	s          *Service

	delayed DelayedEventsAPI
}

func (g serviceSignaler) sendMember(ctx context.Context, roomID id.RoomID, content rtcwire.Membership) error {
	var eventID id.EventID
	var err error
	if g.s.serverSticky() {
		eventID, err = g.s.SendStickyEvent(ctx, roomID, g.memberType, &content, callMemberSticky)
	} else {
		// compat(msc4354): peers count a plain membership as sticky for callMemberSticky.
		eventID, err = g.s.sendPlainMessage(ctx, roomID, g.memberType, &content)
	}
	if err == nil && content.Member.Membership == rtcwire.Joined {
		g.session.memberEvent = eventID
	}
	return err
}

func (g serviceSignaler) scheduleLeave(ctx context.Context, roomID id.RoomID, content rtcwire.Membership, delay time.Duration) (id.DelayID, error) {
	evtType, payload, err := g.s.encryptForRoom(ctx, roomID, event.Type{Type: g.memberType, Class: event.MessageEventType}, &content)
	if err != nil {
		return "", err
	}
	txnID := "crychic-rtc-" + g.s.client.Client.TxnID()
	return scheduleDelayedEvent(ctx, g.s.client.Client, g.delayed, roomID, evtType, payload, delay, callMemberSticky, txnID)
}

func (g serviceSignaler) updateLeave(ctx context.Context, delayID id.DelayID, action event.DelayAction) error {
	return updateDelayedEvent(ctx, g.s.client.Client, g.delayed, delayID, action)
}

func (g serviceSignaler) delegateLeave(ctx context.Context, req *mautrix.ReqRTCLivekitDelegateDelayedLeave) error {
	return g.s.delegateDelayedLeave(ctx, req)
}
