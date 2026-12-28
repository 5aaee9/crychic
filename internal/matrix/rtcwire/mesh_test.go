// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/v2"
	"testing"

	"crychic/internal/msc"

	"maunium.net/go/mautrix/event"
)

func TestFullMeshMember(t *testing.T) {
	for _, typ := range []string{msc.RTCFullMesh.Stable, msc.RTCFullMesh.Unstable} {
		raw := `{"slot_id":"m.call#room","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},` +
			`"transports":{"published":[{"type":"` + typ + `","device_id":"DEV"}],"can_subscribe":["` + typ + `","m.livekit"]},"sticky_key":"a"}`
		c, ok := ParseMember([]byte(raw))
		device, mesh := c.FullMeshDevice()
		if !ok || !mesh || device != "DEV" || !c.CanSubscribeFullMesh() {
			t.Fatalf("%s: %+v device %q", typ, c, device)
		}
		if _, lk := c.LiveKitTransport(); lk {
			t.Fatalf("%s: full mesh read as LiveKit", typ)
		}
	}
	twice, _ := ParseMember([]byte(`{"slot_id":"s","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},` +
		`"transports":{"published":[{"type":"m.full_mesh","device_id":"A"},{"type":"m.full_mesh","device_id":"B"}]},"sticky_key":"a"}`))
	if _, mesh := twice.FullMeshDevice(); mesh {
		t.Fatal("a member listing full mesh twice publishes it")
	}
	noDevice, _ := ParseMember([]byte(`{"slot_id":"s","member":{"id":"a","membership":"join"},"application":{"type":"m.call"},` +
		`"transports":{"published":[{"type":"m.full_mesh"}]},"sticky_key":"a"}`))
	if _, mesh := noDevice.FullMeshDevice(); mesh {
		t.Fatal("full mesh without a device ID is published")
	}
}

func TestJoinTransports(t *testing.T) {
	both := Join(event.RTCCallSlotID, "m", "DEV", "wss://sfu", "x", true)
	raw, err := json.Marshal(both)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := ParseMember(raw)
	device, mesh := c.FullMeshDevice()
	lk, hasLK := c.LiveKitTransport()
	if !ok || !mesh || device != "DEV" || !hasLK || lk.URL != "wss://sfu" || !c.CanSubscribeFullMesh() || !c.CanSubscribeLiveKit() {
		t.Fatalf("SFU and mesh: %s", raw)
	}
	if got := c.Transports.Published[len(c.Transports.Published)-1].Type; got != msc.RTCFullMesh.Unstable {
		t.Fatalf("published %q, want the unstable type", got)
	}

	meshOnly := Join(event.RTCCallSlotID, "m", "DEV", "", "", true)
	if len(meshOnly.Transports.Published) != 1 || !IsFullMesh(meshOnly.Transports.Published[0].Type) {
		t.Fatalf("mesh only: %+v", meshOnly.Transports)
	}
	sfuOnly := Join(event.RTCCallSlotID, "m", "DEV", "wss://sfu", "x", false)
	if _, mesh := sfuOnly.FullMeshDevice(); mesh || sfuOnly.CanSubscribeFullMesh() {
		t.Fatalf("SFU only advertises full mesh: %+v", sfuOnly.Transports)
	}
}

func TestMeshKinds(t *testing.T) {
	for _, n := range []msc.Name{msc.RTCMeshSubscribe, msc.RTCMeshDescription, msc.RTCMeshCandidates, msc.RTCMeshClose} {
		for _, form := range n.Reads() {
			k, ok := MeshKindOf(form)
			if !ok || k.Type() != n.Unstable {
				t.Fatalf("%s: kind %v ok %v sends %q", form, k, ok, k.Type())
			}
		}
	}
	if _, ok := MeshKindOf(msc.RTCEncryptionKey.Stable); ok {
		t.Fatal("encryption key read as a mesh message")
	}
}

const meshCommon = `"room_id":"!r:x","slot_id":"m.call#room","member_id":"bob","claimed_device_id":"BOB","target_member_id":"alice","connection_id":"c1"`

func TestParseMeshMessage(t *testing.T) {
	cases := []struct {
		name string
		kind MeshKind
		raw  string
		ok   bool
	}{
		{"subscribe", MeshSubscribe, `{` + meshCommon + `,"seq":0}`, true},
		{"no seq", MeshSubscribe, `{` + meshCommon + `}`, false},
		{"negative seq", MeshSubscribe, `{` + meshCommon + `,"seq":-1}`, false},
		{"no connection", MeshSubscribe, `{"room_id":"!r:x","slot_id":"s","member_id":"b","claimed_device_id":"B","target_member_id":"a","seq":0}`, false},
		{"offer", MeshDescription, `{` + meshCommon + `,"seq":1,"description":{"type":"offer","sdp":"v=0"},"track_metadata":{"0":{"purpose":"m.usermedia"}}}`, true},
		{"offer without metadata", MeshDescription, `{` + meshCommon + `,"seq":1,"description":{"type":"offer","sdp":"v=0"}}`, false},
		{"answer", MeshDescription, `{` + meshCommon + `,"seq":1,"description":{"type":"answer","sdp":"v=0"}}`, true},
		{"pranswer", MeshDescription, `{` + meshCommon + `,"seq":1,"description":{"type":"pranswer","sdp":"v=0"}}`, false},
		{"candidates", MeshCandidates, `{` + meshCommon + `,"seq":2,"candidates":[{"candidate":"candidate:1 1 udp 1 1.2.3.4 5 typ host","sdpMid":"0","sdpMLineIndex":0},{"candidate":""}]}`, true},
		{"no candidates", MeshCandidates, `{` + meshCommon + `,"seq":2}`, false},
		{"close", MeshClose, `{` + meshCommon + `,"seq":3,"reason":"bye"}`, true},
	}
	for _, tc := range cases {
		m, ok := ParseMeshMessage(tc.kind, []byte(tc.raw))
		if ok != tc.ok {
			t.Errorf("%s: ok %v, want %v (%+v)", tc.name, ok, tc.ok, m)
		}
	}
	m, _ := ParseMeshMessage(MeshCandidates, []byte(cases[8].raw))
	if len(m.Candidates) != 2 || *m.Candidates[0].SDPMid != "0" || m.Candidates[1].Candidate != "" {
		t.Fatalf("candidates: %+v", m.Candidates)
	}
}

func TestControlMessages(t *testing.T) {
	m, ok := ParseControlMessage([]byte(`{"type":"consumption_metadata","consumption_metadata":{"1":{"max_width":320,"max_height":180},"2":{"in_use":false}}}`))
	if !ok || !m.ConsumptionMetadata["1"].Used() || m.ConsumptionMetadata["2"].Used() || m.ConsumptionMetadata["1"].MaxWidth != 320 {
		t.Fatalf("consumption: %+v", m)
	}
	m, ok = ParseControlMessage([]byte(`{"type":"track_metadata","track_metadata":{"0":{"purpose":"m.usermedia","muted":true}}}`))
	if !ok || !m.TrackMetadata["0"].Muted {
		t.Fatalf("track metadata: %+v", m)
	}
	// A subscriber that uses every track with the defaults sends an empty map.
	raw, err := json.Marshal(ControlMessage{Type: ControlConsumptionMetadata, ConsumptionMetadata: ConsumptionMetadata{}})
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := ParseControlMessage(raw); !ok || len(m.ConsumptionMetadata) != 0 {
		t.Fatalf("empty consumption %s: %+v %v", raw, m, ok)
	}
	if _, ok := ParseControlMessage([]byte(`{"type":"future_thing","x":1}`)); ok {
		t.Fatal("unknown control type accepted")
	}
	if _, ok := ParseControlMessage([]byte(`{"type":"description","description":{"type":"offer","sdp":"v=0"}}`)); ok {
		t.Fatal("offer without track metadata accepted")
	}
}
