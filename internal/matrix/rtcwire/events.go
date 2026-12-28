// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/msc"
)

// ElementSlot is the slot ID matrix-js-sdk uses instead of
// event.RTCCallSlotID, which is only read.
// compat(element-call)
const ElementSlot = "m.call#ROOM"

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
func IsCallSlot(s string) bool { return s == ElementSlot || s == event.RTCCallSlotID }

func IsSlot(t string) bool { return t == Stable.Slot || t == Unstable.Slot }
func IsMember(t string) bool {
	return t == Stable.Member || t == Unstable.Member
}

func IsPerMember(t string) bool {
	return t == Stable.PerMember || t == Unstable.PerMember
}
func IsEncryptionKey(t string) bool {
	return t == Stable.EncryptionKey || t == Unstable.EncryptionKey
}

// IsSignaling marks events that stay out of the timeline.
func IsSignaling(t string) bool {
	return IsMember(t) || t == DeclineType
}

// SlotOpenFor treats a slot whose encryption does not match the room as closed.
func SlotOpenFor(c event.RTCSlotEventContent, app string, roomEncrypted bool) bool {
	if c.Status != event.RTCSlotOpen || c.Application == nil || c.Application.Type != app {
		return false
	}
	if roomEncrypted {
		return c.Encryption != nil && IsPerMember(c.Encryption.Type)
	}
	return c.Encryption == nil
}

type IdentityClaim struct {
	ID         string              `json:"id"`
	Membership event.RTCMembership `json:"membership"`
	// user_id and device_id are matrix-js-sdk additions that MatrixRTC does not define; they are only read.
	UserID   id.UserID   `json:"user_id,omitempty"`
	DeviceID id.DeviceID `json:"device_id,omitempty"`
}

type PublishedTransport struct {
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

// Membership is the content of an m.rtc.member sticky event.
type Membership struct {
	LegacyTransports []PublishedTransport  `json:"rtc_transports,omitempty"`
	SlotID           string                `json:"slot_id"`
	Member           IdentityClaim         `json:"member"`
	Application      *event.RTCApplication `json:"application,omitempty"`
	Transports       *Transports           `json:"transports,omitempty"`
	LeaveReason      *event.RTCLeaveReason `json:"leave_reason,omitempty"`
	// StickyKey is also read under MSC4354's unstable name, which matrix-js-sdk writes.
	StickyKey string `json:"sticky_key"`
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
			c.Member.Membership = event.RTCMembershipJoin
		}
	}

	switch c.Member.Membership {
	case event.RTCMembershipJoin:
		return c, c.Application != nil && c.Application.Type != ""
	case event.RTCMembershipLeave:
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
		if (t.Type == LiveKit || t.Type == LiveKitLegacy) && t.URL != "" {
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

// EncryptionKey is an m.rtc.encryption_key. Member, and the keys and device_id
// that ParseEncryptionKey reads, are matrix-js-sdk's names and are only read.
// compat(element-call)
type EncryptionKey struct {
	RoomID   id.RoomID  `json:"room_id"`
	MemberID string     `json:"member_id"`
	MediaKey MediaKey   `json:"media_key"`
	Member   *KeySender `json:"member,omitempty"`
}

// Identity is the member ID that matrix-js-sdk derives for a device.
func Identity(sender, device string) string { return sender + ":" + device }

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

// LiveKit is the MSC4195 transport type, and LiveKitLegacy the type
// matrix-js-sdk still publishes, which is only read.
var (
	LiveKit       = msc.LiveKitTransport.Stable
	LiveKitLegacy = msc.LiveKitTransport.Unstable
)

// Join is a membership that publishes on the LiveKit SFU at url, unless url is
// empty, and over full mesh from deviceID when fullMesh is set.
func Join(slotID, memberID string, deviceID id.DeviceID, url, server string, fullMesh bool) Membership {
	canSub := []string{LiveKit}
	if fullMesh {
		canSub = append(canSub, FullMesh)
	}
	t := &Transports{CanSubscribe: canSub}
	if url != "" {
		t.Published = append(t.Published, PublishedTransport{Type: LiveKit, URL: url, ServerName: server})
	}
	if fullMesh {
		t.Published = append(t.Published, PublishedTransport{Type: FullMesh, DeviceID: deviceID})
	}
	return Membership{
		SlotID:      slotID,
		Member:      IdentityClaim{ID: memberID, Membership: event.RTCMembershipJoin},
		Application: &event.RTCApplication{Type: event.RTCApplicationCall, Intent: event.RTCIntentAudio, Capabilities: []string{msc.RenderAudio.WriteForm(), msc.RenderVideo.WriteForm()}},
		Transports:  t,
		StickyKey:   memberID,
	}
}

func Leave(slotID, memberID, code string) Membership {
	return Membership{
		SlotID:      slotID,
		Member:      IdentityClaim{ID: memberID, Membership: event.RTCMembershipLeave},
		LeaveReason: &event.RTCLeaveReason{Code: code},
		StickyKey:   memberID,
	}
}

// NewEncryptionKey shares key, the media key of member in room.
func NewEncryptionKey(room id.RoomID, member string, key MediaKey) EncryptionKey {
	return EncryptionKey{RoomID: room, MemberID: member, MediaKey: key}
}
