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

// Ring is the matrix-js-sdk notification type that rings.
const Ring = "ring"

// Invite is an MSC4075 invite. RelatesTo and NotificationType are
// matrix-js-sdk notification fields and are only read.
// compat(element-call)
type Invite struct {
	RelatesTo        *event.RelatesTo `json:"m.relates_to,omitempty"`
	SlotID           string           `json:"slot_id,omitempty"`
	SenderTS         int64            `json:"sender_ts,omitzero"`
	Lifetime         int64            `json:"lifetime,omitzero"`
	Mentions         *event.Mentions  `json:"m.mentions,omitempty"`
	StickyKey        string           `json:"sticky_key"`
	NotificationType string           `json:"notification_type,omitempty"`
}

// NewInvite invites mentions to the call in slotID, or withdraws this
// sender's invite when mentions is nil.
func NewInvite(slotID string, mentions *event.Mentions, now time.Time) Invite {
	if mentions == nil {
		return Invite{StickyKey: slotID}
	}
	return Invite{SlotID: slotID, SenderTS: now.UnixMilli(), Lifetime: (90 * time.Second).Milliseconds(), Mentions: mentions, StickyKey: slotID}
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
