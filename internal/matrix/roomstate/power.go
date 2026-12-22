// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package roomstate

import (
	"context"
	"slices"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func Creators(createEvt *event.Event) []id.UserID {
	if createEvt == nil {
		return nil
	}
	create := createEvt.Content.AsCreate()
	if create == nil || !create.SupportsCreatorPower() {
		return nil
	}
	creators := make([]id.UserID, 0, 1+len(create.AdditionalCreators))
	if createEvt.Sender != "" {
		creators = append(creators, createEvt.Sender)
	}
	for _, uid := range create.AdditionalCreators {
		if uid != "" && !slices.Contains(creators, uid) {
			creators = append(creators, uid)
		}
	}
	slices.Sort(creators)
	return creators
}

func IsCreator(pl *event.PowerLevelsEventContent, uid id.UserID) bool {
	return pl != nil && uid != "" && slices.Contains(Creators(pl.CreateEvent), uid)
}

func SendLevel(pl *event.PowerLevelsEventContent, encrypted bool) int {
	if pl == nil {
		return 0
	}
	msg := pl.GetEventLevel(event.EventMessage)
	if !encrypted {
		return msg
	}
	return max(msg, pl.GetEventLevel(event.EventEncrypted))
}

func IsMuted(pl *event.PowerLevelsEventContent, encrypted bool, uid id.UserID) bool {
	if pl == nil || uid == "" || IsCreator(pl, uid) {
		return false
	}
	return pl.GetUserLevel(uid) < SendLevel(pl, encrypted)
}

// CanSend reports whether uid has the power level to send typ in roomID.
func (c *Cache) CanSend(ctx context.Context, roomID id.RoomID, uid id.UserID, typ event.Type) bool {
	pl := c.PowerLevels(ctx, roomID)
	return uid != "" && pl != nil && pl.GetUserLevel(uid) >= pl.GetEventLevel(typ)
}
