// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/matrix/rtcwire"
)

// meshNet connects test meshes, delivering their to-device messages out of order.
type meshNet struct {
	mu      sync.Mutex
	meshes  map[string]*mesh
	members []matrix.CallMember
	sent    map[rtcwire.MeshKind]int
}

func (n *meshNet) peer(memberID string) matrix.MeshPeer {
	return matrix.MeshPeer{UserID: id.UserID("@" + memberID + ":x"), DeviceID: id.DeviceID(memberID + "DEV"), MemberID: memberID}
}

type meshTestSig struct {
	net  *meshNet
	self string
}

func (s meshTestSig) members() []matrix.CallMember {
	s.net.mu.Lock()
	defer s.net.mu.Unlock()
	return append([]matrix.CallMember(nil), s.net.members...)
}

func (s meshTestSig) peerFor(_ context.Context, memberID string) (matrix.MeshPeer, error) {
	return s.net.peer(memberID), nil
}

func (s meshTestSig) send(_ context.Context, peer matrix.MeshPeer, kind rtcwire.MeshKind, msg rtcwire.MeshMessage) error {
	msg.MemberID, msg.TargetMemberID = s.self, peer.MemberID
	s.net.mu.Lock()
	s.net.sent[kind]++
	target := s.net.meshes[peer.MemberID]
	s.net.mu.Unlock()
	if target == nil {
		return errors.New("no such member")
	}
	from := s.net.peer(s.self)
	time.AfterFunc(time.Duration(rand.IntN(40))*time.Millisecond, func() {
		target.signal(matrix.MeshSignal{Kind: kind, From: from, Msg: msg})
	})
	return nil
}

func (meshTestSig) turn(context.Context) (*mautrix.RespTurnServer, error) {
	return nil, errors.New("no TURN in tests")
}

type meshTestPeer struct {
	m      *mesh
	tracks chan string
	gone   chan string
}

func newMeshTestPeer(t *testing.T, n *meshNet, self string) *meshTestPeer {
	t.Helper()
	p := &meshTestPeer{tracks: make(chan string, 4), gone: make(chan string, 4)}
	log := zerolog.Nop()
	m, err := newMesh(t.Context(), &log, meshTestSig{net: n, self: self}, self,
		func(cm matrix.CallMember) bool { return cm.FullMesh },
		func(identity string, track *webrtc.TrackRemote) {
			go func() {
				if _, _, err := track.ReadRTP(); err == nil {
					p.tracks <- identity
				}
			}()
		},
		func(identity string) { p.gone <- identity },
		meshOptions{settings: func(se *webrtc.SettingEngine) {
			se.SetIncludeLoopbackCandidate(true)
			se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.shutdown(time.Second) })
	p.m = m
	n.mu.Lock()
	n.meshes[self] = m
	n.members = append(n.members, matrix.CallMember{UserID: n.peer(self).UserID, DeviceID: n.peer(self).DeviceID, MemberID: self, FullMesh: true})
	n.mu.Unlock()
	return p
}

// inspect runs fn on m's worker and waits for it.
func inspect(t *testing.T, m *mesh, fn func()) {
	t.Helper()
	done := make(chan struct{})
	m.do(func() { fn(); close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("mesh worker stuck")
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestMeshCallAudio(t *testing.T) {
	n := &meshNet{meshes: map[string]*mesh{}, sent: map[rtcwire.MeshKind]int{}}
	a, b := newMeshTestPeer(t, n, "a"), newMeshTestPeer(t, n, "b")
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		tick := time.NewTicker(frameDuration)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				a.m.write([]byte{0xf8, 0xff, 0xfe})
				b.m.write([]byte{0xf8, 0xff, 0xfe})
			}
		}
	}()
	a.m.sync()
	b.m.sync()
	for _, tc := range []struct {
		p    *meshTestPeer
		from string
	}{{a, "b"}, {b, "a"}} {
		select {
		case got := <-tc.p.tracks:
			if got != meshIdentity(tc.from) {
				t.Fatalf("got audio from %q, want %q", got, meshIdentity(tc.from))
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("no audio from %s", tc.from)
		}
	}

	// Both sides move their signalling to the control channel.
	switched := func(m *mesh, other string) bool {
		var ok bool
		inspect(t, m, func() {
			pub, sub := m.pubs[other], m.subs[other]
			ok = pub != nil && sub != nil && pub.switched && sub.switched
		})
		return ok
	}
	waitFor(t, "control channels", func() bool { return switched(a.m, "b") && switched(b.m, "a") })

	// A mute reaches the subscriber as track metadata, without signalling.
	n.mu.Lock()
	before := n.sent[rtcwire.MeshDescription]
	n.mu.Unlock()
	a.m.setMuted(true)
	waitFor(t, "mute metadata", func() bool {
		var muted bool
		inspect(t, b.m, func() {
			for _, info := range b.m.subs["a"].tracks {
				muted = muted || info.Muted
			}
		})
		return muted
	})
	n.mu.Lock()
	after := n.sent[rtcwire.MeshDescription]
	n.mu.Unlock()
	if after != before {
		t.Fatalf("muting sent %d descriptions", after-before)
	}

	// When b leaves, a closes both connections and tells b.
	n.mu.Lock()
	n.members = n.members[:1]
	n.mu.Unlock()
	a.m.sync()
	select {
	case got := <-a.gone:
		if got != meshIdentity("b") {
			t.Fatalf("a lost %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a kept playing b")
	}
	waitFor(t, "b to see the close", func() bool {
		var open bool
		inspect(t, b.m, func() { open = b.m.subs["a"] != nil || b.m.pubs["a"] != nil })
		return !open
	})
}

func TestMeshRefusesUnknownConnection(t *testing.T) {
	n := &meshNet{meshes: map[string]*mesh{}, sent: map[rtcwire.MeshKind]int{}}
	a := newMeshTestPeer(t, n, "a")
	desc := &rtcwire.SessionDescription{Type: rtcwire.SDPAnswer, SDP: "v=0"}
	a.m.signal(matrix.MeshSignal{Kind: rtcwire.MeshDescription, From: n.peer("b"), Msg: rtcwire.MeshMessage{MemberID: "b", ConnectionID: "nope", Description: desc}})
	inspect(t, a.m, func() {
		if len(a.m.pubs) != 0 || len(a.m.subs) != 0 {
			t.Fatal("a description opened a connection")
		}
	})
}

func TestMeshRelayOnlyPolicyAndActiveCallback(t *testing.T) {
	n := &meshNet{meshes: map[string]*mesh{}, sent: map[rtcwire.MeshKind]int{}}
	log := zerolog.Nop()

	// Relay-only with no TURN servers refuses to open a peer connection.
	noTurn, err := newMesh(t.Context(), &log, meshTestSig{net: n, self: "a"}, "a",
		func(cm matrix.CallMember) bool { return cm.FullMesh }, nil, nil,
		meshOptions{relayOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { noTurn.shutdown(time.Second) })
	var pcErr error
	inspect(t, noTurn, func() {
		pcErr = noTurn.newPeerConnection(&meshConn{role: meshPublisher, peer: n.peer("b"), id: "c1"})
	})
	if pcErr == nil {
		t.Fatal("relay-only mesh created a PeerConnection without TURN servers")
	}

	// Relay-only with prefetched TURN uses ICETransportPolicyRelay and reports active transitions.
	var activeEvents []bool
	withTurn, err := newMesh(t.Context(), &log, meshTestSig{net: n, self: "a"}, "a",
		func(cm matrix.CallMember) bool { return cm.FullMesh }, nil, nil,
		meshOptions{
			relayOnly:   true,
			initialTurn: &mautrix.RespTurnServer{URIs: []string{"turns:turn.example:5349"}, Username: "u", Password: "p", TTL: 600},
			onActive:    func(on bool) { activeEvents = append(activeEvents, on) },
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { withTurn.shutdown(time.Second) })
	var policy webrtc.ICETransportPolicy
	inspect(t, withTurn, func() {
		c := &meshConn{role: meshPublisher, peer: n.peer("b"), id: "c2"}
		if err := withTurn.newPeerConnection(c); err != nil {
			t.Fatalf("newPeerConnection: %v", err)
		}
		policy = c.pc.GetConfiguration().ICETransportPolicy
		_ = c.pc.Close()
		withTurn.subscribe(n.peer("b"))
		withTurn.close(withTurn.subs["b"], false, "")
	})
	if policy != webrtc.ICETransportPolicyRelay {
		t.Fatalf("ICETransportPolicy = %v, want Relay", policy)
	}
	if len(activeEvents) != 2 || !activeEvents[0] || activeEvents[1] {
		t.Fatalf("activeEvents = %v, want [true false]", activeEvents)
	}
}
