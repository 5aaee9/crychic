// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtcwire

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	Ring   = "ring"
	Notify = "notification"
)

// Invite carries both MSC4075 slot targeting and Element notification fields.
// compat(element-call)
type Invite struct {
	RelatesTo        *event.RelatesTo `json:"m.relates_to,omitempty"`
	SlotID           string           `json:"slot_id,omitempty"`
	SenderTS         int64            `json:"sender_ts"`
	Lifetime         int64            `json:"lifetime"`
	Mentions         *event.Mentions  `json:"m.mentions,omitempty"`
	StickyKey        string           `json:"sticky_key"`
	NotificationType string           `json:"notification_type"`
	CallIntent       string           `json:"m.call.intent,omitempty"`
}

func NewInvite(slotID string, mentions *event.Mentions, now time.Time) Invite {
	c := Invite{
		SenderTS: now.UnixMilli(), StickyKey: slotID,
		NotificationType: Notify,
	}
	// FIXME: Ruma rejects key-only withdrawals. Replace the same sticky entry
	// with an already expired, silent notification without any mentions.
	if mentions == nil {
		return c
	}
	c.SlotID = slotID
	c.Mentions = mentions
	c.Lifetime = (90 * time.Second).Milliseconds()
	c.CallIntent = "audio"
	if !mentions.Room {
		c.NotificationType = Ring
	}
	return c
}

func (c Invite) MarshalJSON() ([]byte, error) {
	type wire Invite
	return withUnstableStickyKey(wire(c), c.StickyKey)
}

func (c Invite) Withdrawn() bool {
	return c.StickyKey != "" && c.RelatesTo == nil && c.SlotID == "" && c.Lifetime == 0 && c.Mentions == nil
}

func ParseInvite(raw jsontext.Value) (Invite, bool) {
	type plainInvite Invite
	var c plainInvite
	// Zero is valid for both fields, but only a withdrawal can omit them.
	wire := struct {
		*plainInvite
		SenderTS *int64 `json:"sender_ts"`
		Lifetime *int64 `json:"lifetime"`
	}{plainInvite: &c}
	if json.Unmarshal(raw, &wire) != nil || !normalizeNotificationKey(&c.StickyKey, unstableStickyKey(raw)) {
		return Invite(c), false
	}
	if wire.SenderTS != nil {
		c.SenderTS = *wire.SenderTS
	}
	if wire.Lifetime != nil {
		c.Lifetime = *wire.Lifetime
	}
	if c.SenderTS < 0 || c.Lifetime < 0 {
		return Invite(c), false
	}
	if Invite(c).Withdrawn() {
		return Invite(c), true
	}
	if wire.SenderTS == nil || wire.Lifetime == nil || c.Mentions == nil || (!c.Mentions.Room && len(c.Mentions.UserIDs) == 0) {
		return Invite(c), false
	}
	if c.RelatesTo != nil && (c.RelatesTo.Type != event.RelReference || c.RelatesTo.EventID == "") {
		return Invite(c), false
	}
	// Only the referenced membership can establish a legacy notification's slot.
	if c.SlotID == "" {
		return Invite(c), c.RelatesTo != nil
	}
	return Invite(c), c.StickyKey == "" || c.StickyKey == c.SlotID
}

// Decline is the content of an MSC4075 decline.
type Decline struct {
	RelatesTo event.RelatesTo `json:"m.relates_to"`
	StickyKey string          `json:"sticky_key"`
}

func NewDecline(eventID id.EventID) Decline {
	return Decline{
		RelatesTo: event.RelatesTo{Type: event.RelReference, EventID: eventID},
		StickyKey: string(eventID),
	}
}

func (c Decline) MarshalJSON() ([]byte, error) {
	type wire Decline
	return withUnstableStickyKey(wire(c), c.StickyKey)
}

func ParseDecline(raw jsontext.Value) (Decline, bool) {
	var c Decline
	if json.Unmarshal(raw, &c) != nil || c.RelatesTo.Type != event.RelReference || c.RelatesTo.EventID == "" || !normalizeNotificationKey(&c.StickyKey, unstableStickyKey(raw)) {
		return c, false
	}
	return c, c.StickyKey == "" || c.StickyKey == string(c.RelatesTo.EventID)
}

func normalizeNotificationKey(key *string, unstable string) bool {
	if *key == "" {
		*key = unstable
	}
	return unstable == "" || *key == unstable
}
