// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"fmt"
	"slices"

	"github.com/rs/zerolog"
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/hicli/database"
	"crychic/internal/msc"
)

// redactsMember reports whether evt is a kick or ban that asks for the
// target's events to be redacted. It does not check the sender's power level.
func redactsMember(evt *database.Event) bool {
	if evt.Type != event.StateMember.Type || evt.StateKey == nil || *evt.StateKey == string(evt.Sender) || evt.RedactedBy != "" ||
		gjson.GetBytes(evt.Unsigned, gjson.Escape(msc.SoftFailed.Unstable)).Bool() {
		return false
	}
	switch event.Membership(gjson.GetBytes(evt.Content, "membership").Str) {
	case event.MembershipLeave, event.MembershipBan:
	default:
		return false
	}
	// Only a removal from the room ends a stay. Unbanning, revoking an invite
	// and banning someone who already left do not.
	prev := gjson.GetBytes(evt.Unsigned, "prev_content.membership").Str
	if prev != "" && prev != string(event.MembershipJoin) {
		return false
	}
	return slices.ContainsFunc(msc.RedactEvents.Reads(), func(key string) bool {
		return gjson.GetBytes(evt.Content, gjson.Escape(key)).Type == gjson.True
	})
}

// MemberRedactionLevel is the power level a kick or ban needs to redact the
// target's events.
func MemberRedactionLevel(pl *event.PowerLevelsEventContent) int {
	level := pl.Redact()
	if send, ok := pl.Events[event.EventRedaction.Type]; ok {
		level = max(level, send)
	}
	return level
}

// mayRedactMembers reports whether user may redact others' events in roomID.
func (h *HiClient) mayRedactMembers(ctx context.Context, roomID id.RoomID, user id.UserID) bool {
	pl, err := h.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Stringer("room_id", roomID).Msg("Ignoring redaction by kick or ban without readable power levels")
		return false
	} else if pl != nil {
		return pl.GetUserLevel(user) >= MemberRedactionLevel(pl)
	}
	// Without power levels, only the creator is above the default level.
	create, err := h.ClientStore.GetCreate(ctx, roomID)
	if err != nil {
		zerolog.Ctx(ctx).Err(err).Stringer("room_id", roomID).Msg("Ignoring redaction by kick or ban without readable create event")
		return false
	}
	return create != nil && create.Sender == user
}

// fillMemberRedaction marks evt, which is about to be stored, as redacted if
// the kick or ban that ended its sender's stay asks for it (MSC4293).
func (h *HiClient) fillMemberRedaction(ctx context.Context, evt *database.Event) error {
	if evt.RedactedBy != "" || evt.Type == event.StateMember.Type || evt.Type == event.StateCreate.Type {
		return nil
	}
	removal, err := h.DB.Event.GetStayEnd(ctx, evt.RoomID, evt.Sender, evt.Timestamp)
	if err != nil {
		return fmt.Errorf("failed to get end of sender's stay: %w", err)
	}
	if removal != nil && redactsMember(removal) && h.mayRedactMembers(ctx, evt.RoomID, removal.Sender) {
		evt.RedactedBy = removal.ID
	}
	return nil
}

// applyMemberRedaction redacts the stored events of the stay that evt ended if
// evt is a kick or ban that asks for it (MSC4293).
func (h *HiClient) applyMemberRedaction(ctx context.Context, evt *database.Event) error {
	if !redactsMember(evt) || !h.mayRedactMembers(ctx, evt.RoomID, evt.Sender) {
		return nil
	}
	if err := h.DB.Event.RedactStay(ctx, evt); err != nil {
		return fmt.Errorf("failed to redact events of %s: %w", *evt.StateKey, err)
	}
	return nil
}
