// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package hicli

import (
	"context"
	"encoding/json/v2"

	"maunium.net/go/mautrix/event"
)

// eventMentionsUser reports whether evt directly mentions the user, mentions
// the room, or replies to one of the user's messages. This is independent of
// push rules and notification settings.
func (h *HiClient) eventMentionsUser(ctx context.Context, evt *event.Event) bool {
	self := h.Account.UserID
	if self == "" {
		return false
	}
	msg, ok := evt.Content.Parsed.(*event.MessageEventContent)
	if !ok || msg == nil {
		raw := []byte(evt.Content.VeryRaw)
		if len(raw) == 0 && evt.Content.Raw != nil {
			var err error
			raw, err = json.Marshal(evt.Content.Raw)
			if err != nil {
				return false
			}
		}
		if len(raw) == 0 {
			return false
		}
		var parsed event.MessageEventContent
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return false
		}
		msg = &parsed
	}
	if msg.Mentions != nil && (msg.Mentions.Room || msg.Mentions.Has(self)) {
		return true
	}
	if replyTo := msg.RelatesTo.GetReplyTo(); replyTo != "" {
		target, err := h.DB.Event.GetByID(ctx, evt.RoomID, replyTo)
		if err == nil && target != nil && target.Sender == self {
			return true
		}
	}
	return false
}
