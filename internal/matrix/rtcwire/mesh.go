// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// FullMesh is the MSC4575 transport type Crychic publishes.
var FullMesh = msc.RTCFullMesh.WriteForm()

// IsFullMesh reports either spelling of the full mesh transport type.
func IsFullMesh(t string) bool { return t == msc.RTCFullMesh.Stable || t == msc.RTCFullMesh.Unstable }

// MeshControlLabel is the label of a full mesh connection's control channel.
var MeshControlLabel = msc.RTCMeshControl.WriteForm()

// MeshControlID is the data channel ID the control channel is negotiated on.
const MeshControlID uint16 = 0

// Track purposes, as in the VoIP spec.
const (
	PurposeUserMedia   = "m.usermedia"
	PurposeScreenshare = "m.screenshare"
)

// FullMeshDevice is the device a member publishes full mesh media from. A
// member that lists the transport more than once publishes none.
func (c Membership) FullMeshDevice() (id.DeviceID, bool) {
	if c.Transports == nil {
		return "", false
	}
	var device id.DeviceID
	found := false
	for _, t := range c.Transports.Published {
		if !IsFullMesh(t.Type) {
			continue
		}
		if found || t.DeviceID == "" {
			return "", false
		}
		device, found = t.DeviceID, true
	}
	return device, found
}

// CanSubscribeFullMesh reports whether the member takes media over full mesh.
func (c Membership) CanSubscribeFullMesh() bool {
	if c.Transports == nil {
		return false
	}
	for _, t := range c.Transports.CanSubscribe {
		if IsFullMesh(t) {
			return true
		}
	}
	return false
}

// MeshKind is one of the full mesh to-device messages.
type MeshKind uint8

const (
	MeshSubscribe MeshKind = iota + 1
	MeshDescription
	MeshCandidates
	MeshClose
)

func (k MeshKind) name() msc.Name {
	switch k {
	case MeshSubscribe:
		return msc.RTCMeshSubscribe
	case MeshDescription:
		return msc.RTCMeshDescription
	case MeshCandidates:
		return msc.RTCMeshCandidates
	case MeshClose:
		return msc.RTCMeshClose
	}
	return msc.Name{}
}

// Type is the to-device event type Crychic sends the message as.
func (k MeshKind) Type() string { return k.name().WriteForm() }

func (k MeshKind) String() string { return k.name().ReadForm() }

// MeshKindOf maps a to-device event type, under either spelling, to its kind.
func MeshKindOf(t string) (MeshKind, bool) {
	for k := MeshSubscribe; k <= MeshClose; k++ {
		n := k.name()
		if t == n.Stable || t == n.Unstable {
			return k, true
		}
	}
	return 0, false
}

// SessionDescription is an RTCSessionDescriptionInit.
type SessionDescription struct {
	Type string `json:"type"`
	SDP  string `json:"sdp"`
}

const (
	SDPOffer  = "offer"
	SDPAnswer = "answer"
)

// ICECandidate is an RTCIceCandidateInit. An empty Candidate ends the candidates.
type ICECandidate struct {
	Candidate        string  `json:"candidate"`
	SDPMid           *string `json:"sdpMid,omitempty"`
	SDPMLineIndex    *uint16 `json:"sdpMLineIndex,omitempty"`
	UsernameFragment *string `json:"usernameFragment,omitempty"`
}

// TrackInfo describes one track a publisher sends.
type TrackInfo struct {
	Purpose string `json:"purpose"`
	Muted   bool   `json:"muted,omitzero"`
}

// TrackMetadata describes a publisher's tracks by the mid of their transceiver.
type TrackMetadata map[string]TrackInfo

// Consumption is how a subscriber uses one track.
type Consumption struct {
	InUse     *bool `json:"in_use,omitempty"`
	MaxWidth  int   `json:"max_width,omitzero"`
	MaxHeight int   `json:"max_height,omitzero"`
}

// Used reports in_use, which defaults to true.
func (c Consumption) Used() bool { return c.InUse == nil || *c.InUse }

// ConsumptionMetadata tells a publisher how its tracks are used, by mid.
type ConsumptionMetadata map[string]Consumption

// maxMeshEntries bounds the tracks, candidates and the like a peer may list.
const maxMeshEntries = 64

// MeshMessage is the content of a full mesh to-device message.
type MeshMessage struct {
	RoomID          id.RoomID   `json:"room_id"`
	SlotID          string      `json:"slot_id"`
	MemberID        string      `json:"member_id"`
	ClaimedDeviceID id.DeviceID `json:"claimed_device_id"`
	TargetMemberID  string      `json:"target_member_id"`
	ConnectionID    string      `json:"connection_id"`
	Seq             int64       `json:"seq"`

	Description   *SessionDescription `json:"description,omitempty"`
	TrackMetadata TrackMetadata       `json:"track_metadata,omitzero"`
	Candidates    []ICECandidate      `json:"candidates,omitempty"`
	Reason        string              `json:"reason,omitempty"`
}

// ParseMeshMessage reads a kind message and checks its required properties.
func ParseMeshMessage(kind MeshKind, raw jsontext.Value) (MeshMessage, bool) {
	var m MeshMessage
	if json.Unmarshal(raw, &m) != nil || !gjson.GetBytes(raw, "seq").Exists() || m.Seq < 0 {
		return m, false
	}
	if m.RoomID == "" || m.SlotID == "" || m.MemberID == "" || m.ClaimedDeviceID == "" || m.TargetMemberID == "" || m.ConnectionID == "" {
		return m, false
	}
	switch kind {
	case MeshSubscribe, MeshClose:
		return m, true
	case MeshDescription:
		return m, validDescription(m.Description, m.TrackMetadata)
	case MeshCandidates:
		return m, gjson.GetBytes(raw, "candidates").IsArray() && len(m.Candidates) <= maxMeshEntries
	}
	return m, false
}

func validDescription(d *SessionDescription, meta TrackMetadata) bool {
	if d == nil || d.SDP == "" || len(meta) > maxMeshEntries {
		return false
	}
	switch d.Type {
	case SDPOffer:
		return meta != nil
	case SDPAnswer:
		return true
	}
	return false
}

// Control message types.
const (
	ControlTrackMetadata       = "track_metadata"
	ControlConsumptionMetadata = "consumption_metadata"
	ControlDescription         = "description"
	ControlCandidates          = "candidates"
)

// ControlMessage is one message on a connection's control channel.
type ControlMessage struct {
	Type                string              `json:"type"`
	TrackMetadata       TrackMetadata       `json:"track_metadata,omitzero"`
	ConsumptionMetadata ConsumptionMetadata `json:"consumption_metadata,omitzero"`
	Description         *SessionDescription `json:"description,omitempty"`
	Candidates          []ICECandidate      `json:"candidates,omitempty"`
}

// ParseControlMessage reads a control message; ok is false for a malformed
// message or one whose type is unknown, which receivers ignore.
func ParseControlMessage(raw []byte) (ControlMessage, bool) {
	var m ControlMessage
	if json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	switch m.Type {
	case ControlTrackMetadata:
		return m, m.TrackMetadata != nil && len(m.TrackMetadata) <= maxMeshEntries
	case ControlConsumptionMetadata:
		return m, m.ConsumptionMetadata != nil && len(m.ConsumptionMetadata) <= maxMeshEntries
	case ControlDescription:
		return m, validDescription(m.Description, m.TrackMetadata)
	case ControlCandidates:
		return m, m.Candidates != nil && len(m.Candidates) <= maxMeshEntries
	}
	return m, false
}
