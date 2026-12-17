// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// The m.call application from MSC4196 runs in a single slot per room.
const (
	ApplicationCall = "m.call"
	// FIXME: MSC4196 says m.call#room, but matrix-js-sdk and Element Call only know m.call#ROOM.
	// compat(element-call)
	ElementSlot = "m.call#ROOM"
	SpecSlot    = "m.call#room"

	IntentAudio = "m.audio"
	// ElementAudio is the intent matrix-js-sdk reads from m.call.intent.
	ElementAudio = "audio"

	SlotOpen   = "open"
	SlotClosed = "closed"
	Joined     = "join"
	Left       = "leave"
)

// Types are the event and to-device types of one MatrixRTC dialect.
type Types struct {
	Slot, Member, EncryptionKey, PerMember string
}

var (
	Stable   = Types{msc.RTCSlot.Stable, msc.RTCMember.Stable, msc.RTCEncryptionKey.Stable, msc.RTCPerMember.Stable}
	Unstable = Types{msc.RTCSlot.Unstable, msc.RTCMember.Unstable, msc.RTCEncryptionKey.Unstable, msc.RTCPerMember.Unstable}
)

// MSC4075 is still open, so only its unstable forms are sent and read.
var (
	InviteType  = msc.RTCInvite.Unstable
	DeclineType = msc.RTCDecline.Unstable
)

// IsCallSlot reports either spelling of the m.call slot (see ElementSlot).
func IsCallSlot(s string) bool { return s == ElementSlot || s == SpecSlot }

func IsSlot(t string) bool { return t == Stable.Slot || t == Unstable.Slot }
func IsMember(t string) bool {
	return t == Stable.Member || t == Unstable.Member
}

// MemberTypes lists both spellings of the membership event type.
func MemberTypes() []string { return []string{Stable.Member, Unstable.Member} }
func IsPerMember(t string) bool {
	return t == Stable.PerMember || t == Unstable.PerMember
}
func IsEncryptionKey(t string) bool {
	return t == Stable.EncryptionKey || t == Unstable.EncryptionKey
}

// IsSignaling marks events that stay out of the timeline.
func IsSignaling(t string) bool {
	return IsMember(t) || t == DeclineType || t == RoomStateEvent
}

type Application struct {
	Type         string   `json:"type"`
	Intent       string   `json:"intent,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
	// CallIntent is the intent matrix-js-sdk reads (m.call.intent).
	CallIntent string `json:"m.call.intent,omitempty"`
}

type SlotEncryption struct {
	Type string `json:"type"`
}

// Slot is the content of an m.rtc.slot state event.
type Slot struct {
	Status      string          `json:"status"`
	Application *Application    `json:"application,omitempty"`
	Encryption  *SlotEncryption `json:"encryption,omitempty"`
}

// OpenFor treats a slot whose encryption does not match the room as closed.
func (c Slot) OpenFor(app string, roomEncrypted bool) bool {
	if c.Status != SlotOpen || c.Application == nil || c.Application.Type != app {
		return false
	}
	if roomEncrypted {
		return c.Encryption != nil && IsPerMember(c.Encryption.Type)
	}
	return c.Encryption == nil
}

type IdentityClaim struct {
	ID         string `json:"id"`
	Membership string `json:"membership"`
	// user_id and device_id are not in MatrixRTC, but matrix-js-sdk rejects members without them.
	UserID   id.UserID   `json:"user_id,omitempty"`
	DeviceID id.DeviceID `json:"device_id,omitempty"`
}

type PublishedTransport struct {
	LegacyURL  string `json:"livekit_service_url,omitempty"`
	Type       string `json:"type"`
	URL        string `json:"url,omitempty"`
	ServerName string `json:"server_name,omitempty"`
	// DeviceID is the publishing device of a full mesh transport.
	DeviceID id.DeviceID `json:"device_id,omitempty"`
}

type Transports struct {
	Published    []PublishedTransport `json:"published,omitempty"`
	CanSubscribe []string             `json:"can_subscribe,omitempty"`
}

type LeaveReason struct {
	Code   string `json:"code"`
	Reason string `json:"reason,omitempty"`
}

// Membership is the content of an m.rtc.member sticky event.
type Membership struct {
	LegacyTransports []PublishedTransport `json:"rtc_transports,omitempty"`
	SlotID           string               `json:"slot_id"`
	Member           IdentityClaim        `json:"member"`
	Application      *Application         `json:"application,omitempty"`
	Transports       *Transports          `json:"transports,omitempty"`
	LeaveReason      *LeaveReason         `json:"leave_reason,omitempty"`
	// StickyKey is also written under MSC4354's unstable name, which matrix-js-sdk reads.
	StickyKey string `json:"sticky_key"`
}

func (c Membership) MarshalJSON() ([]byte, error) {
	type wire Membership
	return withUnstableStickyKey(wire(c), c.StickyKey)
}

// withUnstableStickyKey marshals v and adds key under MSC4354's unstable name.
func withUnstableStickyKey(v any, key string) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil || key == "" {
		return raw, err
	}
	return sjson.SetBytes(raw, msc.StickyKey.Unstable, key)
}

// unstableStickyKey reads the sticky key under MSC4354's unstable name.
func unstableStickyKey(raw jsontext.Value) string {
	return gjson.GetBytes(raw, msc.StickyKey.Unstable).Str
}

func rtcStickyKey(stable, unstable string) string {
	if stable == "" {
		return unstable
	}
	if unstable != "" && unstable != stable {
		return ""
	}
	return stable
}

func ParseMember(raw jsontext.Value) (Membership, bool) {
	var c Membership
	if json.Unmarshal(raw, &c) != nil {
		return c, false
	}
	c.StickyKey = rtcStickyKey(c.StickyKey, unstableStickyKey(raw))
	if c.SlotID == "" || c.Member.ID == "" || c.StickyKey != c.Member.ID {
		return c, false
	}
	if len(c.LegacyTransports) > 0 {
		if c.Transports != nil || c.Member.UserID == "" || c.Member.DeviceID == "" {
			return c, false
		}
		c.Transports = &Transports{Published: c.LegacyTransports, CanSubscribe: []string{LiveKitLegacy}}
		if c.Member.Membership == "" && c.Application != nil {
			c.Member.Membership = Joined
		}
	}

	switch c.Member.Membership {
	case Joined:
		return c, c.Application != nil && c.Application.Type != ""
	case Left:
		return c, true
	}
	return c, false
}

// LiveKitTransport returns the member's LiveKit transport, under either type name.
func (c Membership) LiveKitTransport() (PublishedTransport, bool) {
	if c.Transports == nil {
		return PublishedTransport{}, false
	}
	for _, t := range c.Transports.Published {
		if (t.Type == LiveKit || t.Type == LiveKitLegacy) && (t.URL != "" || t.LegacyURL != "") {
			t.Type = LiveKit
			return t, true
		}
	}
	return PublishedTransport{}, false
}

func (c Membership) CanSubscribeLiveKit() bool {
	return c.Transports != nil && (slices.Contains(c.Transports.CanSubscribe, LiveKit) ||
		slices.Contains(c.Transports.CanSubscribe, LiveKitLegacy))
}

type MediaKey struct {
	Key   string `json:"key"`
	Index int    `json:"index"`
}

func (k *MediaKey) UnmarshalJSON(raw []byte) error {
	var v struct {
		Key   string `json:"key"`
		Index *uint8 `json:"index"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if v.Index == nil {
		return errors.New("missing media key index")
	}
	*k = MediaKey{Key: v.Key, Index: int(*v.Index)}
	return nil
}

// KeySender is matrix-js-sdk's description of a key's sender.
type KeySender struct {
	ID              string      `json:"id,omitempty"`
	ClaimedDeviceID id.DeviceID `json:"claimed_device_id"`
}

// KeySession identifies the room-wide call in legacy io.element.call.encryption_keys messages.
type KeySession struct {
	Application string `json:"application"`
	CallID      string `json:"call_id"`
	Scope       string `json:"scope"`
}

// EncryptionKey is an m.rtc.encryption_key; Keys, Member, DeviceID, CallID,
// SentTS, and Session are the older Element Call / js-sdk names.
// compat(element-call)
type EncryptionKey struct {
	RoomID   id.RoomID   `json:"room_id"`
	MemberID string      `json:"member_id"`
	MediaKey MediaKey    `json:"media_key"`
	Keys     *MediaKey   `json:"keys,omitempty"`
	Member   *KeySender  `json:"member,omitempty"`
	DeviceID id.DeviceID `json:"device_id,omitempty"`
	CallID   *string     `json:"call_id,omitempty"`
	SentTS   int64       `json:"sent_ts,omitzero"`
	Session  *KeySession `json:"session,omitempty"`
}

func ParseEncryptionKey(sender id.UserID, raw jsontext.Value) (EncryptionKey, bool) {
	var c EncryptionKey
	var wire struct {
		*EncryptionKey
		Device id.DeviceID    `json:"device_id"`
		Legacy jsontext.Value `json:"keys"`
	}
	wire.EncryptionKey = &c
	if json.Unmarshal(raw, &wire) != nil || c.RoomID == "" {
		return c, false
	}
	if c.Member != nil {
		if c.MemberID == "" {
			c.MemberID = c.Member.ID
		} else if c.Member.ID != "" && c.Member.ID != c.MemberID {
			return c, false
		}
	}
	if wire.Device != "" {
		if c.Member == nil {
			c.Member = &KeySender{}
		}
		if c.Member.ClaimedDeviceID != "" && c.Member.ClaimedDeviceID != wire.Device {
			return c, false
		}
		c.Member.ClaimedDeviceID = wire.Device
		if c.MemberID == "" && sender != "" {
			c.MemberID = Identity(string(sender), string(wire.Device))
		}
	}
	if len(wire.Legacy) > 0 {
		var key MediaKey
		if wire.Legacy[0] == '[' {
			// compat(element-call): pre-sticky clients sent a history of keys, newest index wins.
			var entries []MediaKey
			if json.Unmarshal(wire.Legacy, &entries) != nil {
				return c, false
			}
			for _, entry := range entries {
				if entry.Key != "" && (key.Key == "" || entry.Index > key.Index) {
					key = entry
				}
			}
		} else if json.Unmarshal(wire.Legacy, &key) != nil {
			return c, false
		}
		if c.MediaKey.Key != "" && (key.Index != c.MediaKey.Index || strings.TrimRight(key.Key, "=") != strings.TrimRight(c.MediaKey.Key, "=")) {
			return c, false
		}
		c.MediaKey = key
	}
	return c, c.MemberID != "" && c.MediaKey.Key != ""
}

// LiveKit is the MSC4195 transport type, and LiveKitLegacy the type the
// reference implementations still publish.
var (
	LiveKit       = msc.LiveKitTransport.Stable
	LiveKitLegacy = msc.LiveKitTransport.Unstable
)

// Join is a membership that publishes on the LiveKit SFU at url, unless url is
// empty, and over full mesh from deviceID when fullMesh is set.
func Join(slotID, memberID string, userID id.UserID, deviceID id.DeviceID, url, server string, fullMesh bool) Membership {
	canSub := []string{LiveKit, LiveKitLegacy}
	if fullMesh {
		canSub = append(canSub, FullMesh)
	}
	t := &Transports{CanSubscribe: canSub}
	if url != "" {
		// Also publish the legacy livekit type: clients that only know it use the first transport.
		t.Published = append(t.Published,
			PublishedTransport{Type: LiveKit, URL: url, ServerName: server},
			PublishedTransport{Type: LiveKitLegacy, URL: url, ServerName: server},
		)
	}
	if fullMesh {
		t.Published = append(t.Published, PublishedTransport{Type: FullMesh, DeviceID: deviceID})
	}
	return Membership{
		SlotID:      slotID,
		Member:      IdentityClaim{ID: memberID, Membership: Joined, UserID: userID, DeviceID: deviceID},
		Application: &Application{Type: ApplicationCall, Intent: IntentAudio, CallIntent: ElementAudio, Capabilities: []string{msc.RenderAudio.WriteForm()}},
		Transports:  t,
		StickyKey:   memberID,
	}
}

func Leave(slotID, memberID, code string) Membership {
	return Membership{
		SlotID:      slotID,
		Member:      IdentityClaim{ID: memberID, Membership: Left},
		LeaveReason: &LeaveReason{Code: code},
		StickyKey:   memberID,
	}
}

// MemberType follows the oldest participant. EC 0.30 still opens an unstable
// slot, but consumes only stable membership events.
func MemberType(first string) string {
	if first == Unstable.Member {
		return first
	}
	return Stable.Member
}

func KeyType(memberType, slot string) string {
	if memberType == Stable.Member || slot == SpecSlot {
		return Stable.EncryptionKey
	}
	return Unstable.EncryptionKey
}

func paddedBase64(b64 string) string {
	unpadded := strings.TrimRight(b64, "=")
	if rem := len(unpadded) % 4; rem != 0 {
		return unpadded + strings.Repeat("=", 4-rem)
	}
	return unpadded
}

func NewEncryptionKey(kind string, room id.RoomID, member string, device id.DeviceID, key MediaKey) EncryptionKey {
	c := EncryptionKey{RoomID: room, MemberID: member, MediaKey: key, Member: &KeySender{ClaimedDeviceID: device}}
	if kind == Unstable.EncryptionKey {
		legacyKey := MediaKey{Key: paddedBase64(key.Key), Index: key.Index}
		emptyCallID := ""
		c.Keys = &legacyKey
		c.Member.ID = member
		c.DeviceID = device
		c.CallID = &emptyCallID
		c.SentTS = time.Now().UnixMilli()
		c.Session = &KeySession{Application: ApplicationCall, CallID: "", Scope: "m.room"}
	}
	return c
}
