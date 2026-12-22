// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"time"

	"github.com/pion/webrtc/v4"
	"maunium.net/go/mautrix"

	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
)

// meshLeaveWait bounds how long leaving waits for the full mesh close messages.
const meshLeaveWait = time.Second

// callMeshSignaler signals a call's full mesh connections over Matrix.
type callMeshSignaler struct{ k *call }

func (s callMeshSignaler) members() []calls.CallMember { return s.k.svc.CallMembers(s.k.roomID) }

func (s callMeshSignaler) peerFor(ctx context.Context, memberID string) (calls.MeshPeer, error) {
	return s.k.svc.MeshPeerFor(ctx, s.k.session, memberID)
}

func (s callMeshSignaler) send(ctx context.Context, peer calls.MeshPeer, kind rtcwire.MeshKind, msg rtcwire.MeshMessage) error {
	return s.k.svc.SendMesh(ctx, s.k.session, peer, kind, msg)
}

func (s callMeshSignaler) turn(ctx context.Context) (*mautrix.RespTurnServer, error) {
	return s.k.svc.TurnServers(ctx)
}

// wantMesh reports whether to receive m over full mesh: only when it publishes
// full mesh and its audio cannot come from the SFU this device is on, so that
// no member is heard twice.
func (k *call) wantMesh(m calls.CallMember) bool {
	return k.mesh != nil && m.FullMesh && (!k.session.HasSFU() || k.session.SFUKey(m.SFU) == "")
}

// meshTrack plays a member's microphone that arrived over full mesh. DTLS
// encrypts it end to end, so it has no frame encryption to remove.
func (k *call) meshTrack(identity string, track *webrtc.TrackRemote) {
	s, err := newRemoteStream(identity, nil)
	if err != nil {
		k.log().Warn().Err(err).Str("identity", identity).Msg("Failed to create remote call audio stream")
		return
	}
	s.peer.Store(k.peerOf(identity))
	s.track = track
	k.installAudio(s)
	go func() { defer k.trackUnsubscribed(track); readTrack(track, s.push) }()
}

func (k *call) meshScreenAudio(identity string, track *webrtc.TrackRemote) {
	s, err := newScreenAudioStream(identity, nil)
	if err != nil {
		k.log().Warn().Err(err).Str("identity", identity).Msg("Failed to create remote screen audio stream")
		return
	}
	s.peer.Store(k.peerOf(identity))
	s.track = track
	k.installAudio(s)
	go func() { defer k.trackUnsubscribed(track); readTrack(track, s.push) }()
}

func (k *call) meshGone(identity string) {
	k.audioMu.Lock()
	defer k.audioMu.Unlock()
	if k.eng != nil {
		screenID := screenIdentity(identity)
		k.eng.removeStream(func(s *remoteStream) bool { return s.identity == identity || s.identity == screenID })
	}
}

func (k *call) directCallMode(meshActive bool) state.DirectCallMode {
	if k.session == nil || !k.session.FullMesh {
		return state.DirectCallNone
	}
	if k.session.HasSFU() && !meshActive {
		return state.DirectCallNone
	}
	if k.session.FullMeshRelayOnly {
		return state.DirectCallRelayed
	}
	return state.DirectCallDirect
}

func (k *call) meshActiveChanged(active bool) {
	k.meshActive.Store(active)
	mode := k.directCallMode(active)
	k.ctl.update(func(st *state.ActiveCall) {
		if st.Active() {
			st.DirectCall = mode
		}
	})
}
