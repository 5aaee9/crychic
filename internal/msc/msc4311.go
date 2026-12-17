// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4311 = register(Proposal{Number: 4311, Title: "Ensuring the create event is available on invites", Status: Released, Spec: mautrix.SpecV116}).amends(spec.EventsStrippedState, spec.RoomV12)

// InviteRoomState is the stripped state list sync carries for invites.
var InviteRoomState = MSC4311.define(Name{Stable: "invite_room_state", Write: WriteNone})
