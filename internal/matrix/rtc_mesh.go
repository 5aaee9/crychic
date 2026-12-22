// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/rtcwire"
)

const (
	// meshSubscribeGrace keeps a subscribe that arrived before its sender's membership.
	meshSubscribeGrace = 10 * time.Second
	meshPendingMax     = 32
)

// MeshPeer is the authenticated device of a call member on the other end of a
// full mesh connection.
type MeshPeer struct {
	UserID   id.UserID
	DeviceID id.DeviceID
	MemberID string
}

// MeshSignal is a full mesh to-device message whose sender passed every
// MSC4575 check apart from seq ordering and the current connection.
type MeshSignal struct {
	Kind rtcwire.MeshKind
	From MeshPeer
	Msg  rtcwire.MeshMessage
}

// MeshHandler receives full mesh signals on the sync goroutine; it must not block.
type MeshHandler func(MeshSignal)

// ErrMeshPeerUnavailable means a member's full mesh device could not be authenticated.
var ErrMeshPeerUnavailable = errors.New("call member's device cannot be verified")

type pendingMesh struct {
	sender    id.UserID
	senderKey id.SenderKey
	kind      rtcwire.MeshKind
	msg       rtcwire.MeshMessage
	at        time.Time
}

type meshState struct {
	mu      sync.Mutex
	handler MeshHandler
	pending []pendingMesh
}

// SetMeshHandler sets who receives this account's full mesh signals.
func (s *Service) SetMeshHandler(fn MeshHandler) {
	s.mesh.mu.Lock()
	defer s.mesh.mu.Unlock()
	s.mesh.handler = fn
	s.mesh.pending = nil
}

func (s *Service) deliverMesh(sig MeshSignal) {
	s.mesh.mu.Lock()
	fn := s.mesh.handler
	s.mesh.mu.Unlock()
	if fn != nil {
		fn(sig)
	}
}

// TurnServers returns the homeserver's TURN credentials for call connections.
func (s *Service) TurnServers(ctx context.Context) (*mautrix.RespTurnServer, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return s.client.Client.TurnServer(ctx)
}

// memberDevice is the device a joined member's event belongs to: the Megolm
// sender in encrypted rooms, else the device the member claims. It must be
// cross-signed by its owner. want, if set, is the device the caller expects.
func (s *Service) memberDevice(ctx context.Context, roomID id.RoomID, m rtcMember, want id.DeviceID, refresh bool) (*id.Device, string) {
	if s.client == nil || s.client.CryptoStore == nil || s.client.Crypto == nil {
		return nil, "no_crypto"
	}
	var d *id.Device
	lookup := func() {
		if m.Event.MegolmSessionID != "" {
			if sk := s.memberSenderKey(ctx, roomID, m); sk != "" {
				d = s.deviceByIdentityKey(ctx, m.Event.Sender, sk)
			}
			return
		}
		if want != "" {
			d, _ = s.client.CryptoStore.GetDevice(ctx, m.Event.Sender, want)
		}
	}
	lookup()
	if (d == nil || !s.crossSignedDevice(ctx, d)) && refresh && s.refreshCallUserKeys(ctx, m.Event.Sender) {
		lookup()
	}
	switch {
	case d == nil && m.Event.MegolmSessionID == "" && want == "":
		return nil, "no_device_claim"
	case d == nil:
		return nil, "unknown_device"
	case want != "" && d.DeviceID != want:
		return nil, "device_mismatch"
	case !s.crossSignedDevice(ctx, d):
		return nil, "not_cross_signed"
	}
	return d, ""
}

// eventDevice is the device a member names for itself in its event.
func eventDevice(c rtcwire.Membership) id.DeviceID {
	if c.Member.DeviceID != "" {
		return c.Member.DeviceID
	}
	d, _ := c.FullMeshDevice()
	return d
}

func (s *Service) sessionMember(c *CallSession, memberID string) (rtcMember, bool) {
	for _, m := range s.rtc.get(c.RoomID) {
		if m.Content.Member.ID == memberID && m.Content.SlotID == c.slot.id {
			return m, true
		}
	}
	return rtcMember{}, false
}

// MeshPeerFor authenticates the device a joined member publishes full mesh from.
func (s *Service) MeshPeerFor(ctx context.Context, c *CallSession, memberID string) (MeshPeer, error) {
	m, ok := s.sessionMember(c, memberID)
	if !ok {
		return MeshPeer{}, ErrMeshPeerUnavailable
	}
	device, mesh := m.Content.FullMeshDevice()
	if !mesh {
		return MeshPeer{}, ErrMeshPeerUnavailable
	}
	d, reason := s.memberDevice(ctx, c.RoomID, m, device, true)
	if d == nil {
		s.log.Warn().Stringer("room_id", c.RoomID).Stringer("user_id", m.Event.Sender).Str("member_id", memberID).Str("reason", reason).Msg("Ignoring a member's full mesh transport")
		return MeshPeer{}, ErrMeshPeerUnavailable
	}
	return MeshPeer{UserID: m.Event.Sender, DeviceID: d.DeviceID, MemberID: memberID}, nil
}

// SendMesh fills in the common properties of msg and sends it, Olm-encrypted, to peer.
func (s *Service) SendMesh(ctx context.Context, c *CallSession, peer MeshPeer, kind rtcwire.MeshKind, msg rtcwire.MeshMessage) error {
	if s.client == nil || s.client.Client == nil {
		return mxerr.ErrClientUnavailable
	}
	msg.RoomID, msg.SlotID, msg.MemberID, msg.ClaimedDeviceID, msg.TargetMemberID = c.RoomID, c.slot.id, c.MemberID, c.DeviceID, peer.MemberID
	req := &mautrix.ReqSendToDevice{Messages: map[id.UserID]map[id.DeviceID]*event.Content{
		peer.UserID: {peer.DeviceID: &event.Content{Parsed: &msg}},
	}}
	_, err := s.client.SendToDevice(ctx, event.Type{Type: kind.Type(), Class: event.ToDeviceEventType}, req, true)
	return err
}

// handleMeshSignal checks a full mesh to-device message and hands it on.
func (s *Service) handleMeshSignal(ctx context.Context, td *jsoncmd.SyncToDevice, kind rtcwire.MeshKind) {
	drop := func(reason string) {
		s.log.Debug().Stringer("sender", td.Sender).Stringer("type", td.Type).Str("reason", reason).Msg("Dropping full mesh signal")
	}
	if !td.Encrypted || td.SenderKey == "" {
		drop("unencrypted")
		return
	}
	msg, ok := rtcwire.ParseMeshMessage(kind, td.Content)
	if !ok {
		drop("parse_failed")
		return
	}
	s.routeMesh(ctx, pendingMesh{sender: td.Sender, senderKey: td.SenderKey, kind: kind, msg: msg, at: time.Now()})
}

// routeMesh delivers p, holds an early subscribe, or retries once the sender's keys are fetched.
func (s *Service) routeMesh(ctx context.Context, p pendingMesh) {
	drop := func(reason string) {
		s.log.Debug().Stringer("sender", p.sender).Stringer("kind", p.kind).Str("member_id", p.msg.MemberID).Str("reason", reason).Msg("Dropping full mesh signal")
	}
	sig, reason := s.acceptMesh(ctx, p, false)
	switch reason {
	case "":
		s.deliverMesh(sig)
	case "no_member":
		if p.kind == rtcwire.MeshSubscribe {
			s.holdMesh(p)
			return
		}
		drop(reason)
	case "unknown_device", "not_cross_signed":
		// The sender's keys may not be cached yet; fetch them off the sync goroutine.
		go func() {
			ctx := s.log.WithContext(context.Background())
			if sig, reason := s.acceptMesh(ctx, p, true); reason == "" {
				s.deliverMesh(sig)
			} else {
				drop(reason)
			}
		}()
	default:
		drop(reason)
	}
}

// acceptMesh applies MSC4575's checks against the current call and memberships.
func (s *Service) acceptMesh(ctx context.Context, p pendingMesh, refresh bool) (MeshSignal, string) {
	c := s.ActiveCall()
	if c == nil || !c.FullMesh || p.msg.RoomID != c.RoomID || p.msg.SlotID != c.slot.id || p.msg.TargetMemberID != c.MemberID {
		return MeshSignal{}, "not_in_session"
	}
	m, ok := s.sessionMember(c, p.msg.MemberID)
	if !ok {
		return MeshSignal{}, "no_member"
	}
	if m.Event.Sender != p.sender {
		return MeshSignal{}, "sender_mismatch"
	}
	d, reason := s.memberDevice(ctx, c.RoomID, m, eventDevice(m.Content), refresh)
	switch {
	case d == nil:
		return MeshSignal{}, reason
	case d.DeviceID != p.msg.ClaimedDeviceID:
		return MeshSignal{}, "claimed_device_mismatch"
	case d.IdentityKey != p.senderKey:
		return MeshSignal{}, "olm_device_mismatch"
	}
	return MeshSignal{Kind: p.kind, From: MeshPeer{UserID: p.sender, DeviceID: d.DeviceID, MemberID: p.msg.MemberID}, Msg: p.msg}, ""
}

// holdMesh keeps a subscribe until its sender's membership arrives.
func (s *Service) holdMesh(p pendingMesh) {
	s.mesh.mu.Lock()
	defer s.mesh.mu.Unlock()
	s.mesh.pending = slices.DeleteFunc(s.mesh.pending, func(o pendingMesh) bool { return p.at.Sub(o.at) > meshSubscribeGrace })
	if len(s.mesh.pending) >= meshPendingMax {
		s.mesh.pending = s.mesh.pending[1:]
	}
	s.mesh.pending = append(s.mesh.pending, p)
}

// retryHeldMesh delivers the held subscribes whose memberships have arrived.
func (s *Service) retryHeldMesh(ctx context.Context, roomID id.RoomID) {
	now := time.Now()
	s.mesh.mu.Lock()
	var held []pendingMesh
	s.mesh.pending = slices.DeleteFunc(s.mesh.pending, func(p pendingMesh) bool {
		if now.Sub(p.at) > meshSubscribeGrace {
			return true
		}
		if p.msg.RoomID == roomID {
			held = append(held, p)
			return true
		}
		return false
	})
	s.mesh.mu.Unlock()
	for _, p := range held {
		s.routeMesh(ctx, p)
	}
}
