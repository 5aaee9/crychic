// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"maunium.net/go/mautrix/id"
)

// CallSlot is whether a room allows calls, from its m.call slot.
type CallSlot uint8

const (
	// CallSlotAbsent means nobody has turned calls on in the room.
	CallSlotAbsent CallSlot = iota
	CallSlotOpen
	CallSlotClosed
)

// CallStreamKind distinguishes camera video from screen sharing streams.
type CallStreamKind uint8

const (
	CallStreamCamera CallStreamKind = iota
	CallStreamScreen
)

// CallStream describes one published video or screen-share stream in a call.
// Value-comparable so UI state signals can diff slices with slices.Equal.
type CallStream struct {
	ID        string
	MemberID  string
	Kind      CallStreamKind
	Muted     bool
	Width     int
	Height    int
	Encrypted bool
}

// CallCapabilities reports which media actions the running call supports.
type CallCapabilities struct {
	Audio       bool
	Video       bool
	ScreenShare bool
	ScreenAudio bool
}

// CallParticipant is a member joined to a room's call.
type CallParticipant struct {
	UserID    id.UserID
	MemberID  string
	Name      string
	AvatarMXC id.ContentURIString
	ColorIdx  int
	// Own marks a membership of this account, on this device or another.
	Own           bool
	JoinedAt      time.Time
	AudioMuted    bool
	VideoOn       bool
	ScreenSharing bool
}

// RoomCall is the call state of one room.
type RoomCall struct {
	Slot         CallSlot
	Participants []CallParticipant
	// Ringing means this account's invite is still waiting for an answer.
	Ringing bool
	// DeclinedBy lists who declined this account's current invite.
	DeclinedBy []id.UserID
}

// CallPhase is where this device's call stands.
type CallPhase uint8

const (
	CallIdle CallPhase = iota
	CallConnecting
	CallConnected
	CallReconnecting
	// CallFailed keeps the reason in ActiveCall.Failure until dismissed.
	CallFailed
)

// CallQuality is the SFU's view of this device's connection.
type CallQuality uint8

const (
	CallQualityUnknown CallQuality = iota
	CallQualityGood
	CallQualityFair
	CallQualityPoor
)

// CallReceiveHealth says how far a member's audio got towards this device.
// The values are ordered from least to most progress; CallReceiveOK is also
// used while a member is still settling in.
type CallReceiveHealth uint8

const (
	CallReceiveOK CallReceiveHealth = iota
	// CallReceiveNoTrack: no audio track from the member was subscribed.
	CallReceiveNoTrack
	// CallReceiveNoPackets: the track is subscribed but carries no packets.
	CallReceiveNoPackets
	// CallReceiveNoKey: packets arrive but the member's media key has not.
	CallReceiveNoKey
	// CallReceiveDecryptFailing: packets and a key arrive but no frame decrypts.
	CallReceiveDecryptFailing
)

// CallSendHealth says whether this device's audio reaches the call.
type CallSendHealth uint8

const (
	CallSendOK CallSendHealth = iota
	// CallSendNotPublished: the microphone track is not published.
	CallSendNotPublished
	// CallSendUnconfirmed: audio is sent but no receiver reports getting it.
	CallSendUnconfirmed
)

// CallFailure says why a call could not start or went down.
type CallFailure uint8

const (
	CallFailureNone CallFailure = iota
	// CallFailureServer: the homeserver lacks MatrixRTC features (see Missing).
	CallFailureServer
	// CallFailureNoSFU: no call server to publish on.
	CallFailureNoSFU
	// CallFailureNotEnabled: the room has calls off and this user may not turn them on.
	CallFailureNotEnabled
	// CallFailureAudio: the platform has no voice audio, or the microphone was refused.
	CallFailureAudio
	// CallFailureDirectDisabled: no call server is available and peer-to-peer calls are disallowed for this room.
	CallFailureDirectDisabled
	// CallFailureNoRelay: relay-only direct calls are enabled, but the homeserver provides no TURN server.
	CallFailureNoRelay
	// CallFailureConnection: the call was up and its connection could not be restored.
	CallFailureConnection
	// CallFailureJoin: joining failed in a way no other failure names.
	CallFailureJoin
	// CallFailureHomeserver: the homeserver could not set the call up.
	CallFailureHomeserver
	// CallFailureToken: FailureHost did not hand out a call server token.
	CallFailureToken
	// CallFailureCallServer: the call server at FailureHost could not be connected to.
	CallFailureCallServer
	// CallFailureMedia: the call server at FailureHost answered, but no audio got through.
	CallFailureMedia
	// CallFailureAnnounce: the homeserver did not take this device's call membership.
	CallFailureAnnounce
	// CallFailureAudioBusy: another app holds the microphone.
	CallFailureAudioBusy
	// CallFailureAudioDevice: the chosen audio device is not connected.
	CallFailureAudioDevice
)

// CallCause narrows a call failure down to what went wrong on the network.
type CallCause uint8

const (
	CallCauseUnknown CallCause = iota
	CallCauseUnreachable
	CallCauseTimeout
	CallCauseCertificate
	CallCauseProxy
	// CallCauseRefused: the server rejected the request (HTTP 401 or 403).
	CallCauseRefused
	CallCauseRateLimited
	CallCauseServerError
)

// DirectCallMode reports whether the active call uses peer-to-peer media.
type DirectCallMode uint8

const (
	DirectCallNone DirectCallMode = iota
	// DirectCallDirect means peer-to-peer media connects directly (peers may see IP addresses).
	DirectCallDirect
	// DirectCallRelayed means peer-to-peer media is forced through a TURN relay.
	DirectCallRelayed
)

// ActiveCall is this device's call, across accounts.
type ActiveCall struct {
	AccountKey    string
	RoomID        id.RoomID
	RoomName      string
	LocalMemberID string
	Phase         CallPhase
	Failure       CallFailure
	// Missing lists the homeserver features absent for CallFailureServer.
	Missing      []string
	FailureCause CallCause
	// FailureHost names the server a failure happened at, when that is not the homeserver.
	FailureHost  string
	StartedAt    time.Time
	Encrypted    bool
	Capabilities CallCapabilities

	Muted bool
	// PushToTalk transmits only while Talking.
	PushToTalk                   bool
	Talking                      bool
	CameraPending, ScreenPending bool
	CameraOn                     bool
	ScreenSharing                bool

	InputDevice  string
	OutputDevice string
	// OutputRoute is where the call plays on a phone.
	OutputRoute audio.OutputRoute
	// EchoCancellation is false when the platform could not cancel echo.
	EchoCancellation bool
	NoiseSuppression bool

	LocalLevel float32
	// Speaking holds the member IDs heard in the last moment.
	Speaking map[string]bool
	// Streams holds active camera and screen-share tracks in the call.
	Streams []CallStream
	Quality CallQuality
	// UnknownStreams counts SFU participants that match no member.
	UnknownStreams int
	DirectCall     DirectCallMode
	// ReceiveHealth holds the members whose audio does not reach this device.
	ReceiveHealth map[string]CallReceiveHealth
	SendHealth    CallSendHealth
}

// Active reports whether a call is starting or running.
func (c ActiveCall) Active() bool {
	return c.Phase == CallConnecting || c.Phase == CallConnected || c.Phase == CallReconnecting
}

// HasVideoStreams reports whether any non-muted camera or screen stream is live.
func (c ActiveCall) HasVideoStreams() bool {
	for _, s := range c.Streams {
		if !s.Muted {
			return true
		}
	}
	return false
}

// IncomingCall is an active invite to a room's call aimed at this account.
type IncomingCall struct {
	RoomID    id.RoomID
	InviteID  id.EventID
	Sender    id.UserID
	Name      string
	AvatarMXC id.ContentURIString
	RoomName  string
	IsDM      bool
	HasVideo  bool
	// Ring asks for a ringtone; otherwise the invite shows silently.
	Ring  bool
	Until time.Time
}

// Ongoing reports whether anyone is in the call.
func (c RoomCall) Ongoing() bool { return len(c.Participants) > 0 }

// Since is when the earliest current participant joined.
func (c RoomCall) Since() time.Time {
	var since time.Time
	for _, p := range c.Participants {
		if since.IsZero() || p.JoinedAt.Before(since) {
			since = p.JoinedAt
		}
	}
	return since
}
