// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4267 = register(Proposal{Number: 4267, Title: "Automatically forgetting rooms on leave", Status: Released, Spec: mautrix.SpecV118}).amends(spec.RoomsRoomMembership, spec.CapabilitiesMForgetForcedUponLeaveCapability)

var ForgetForcedUponLeave = MSC4267.define(Name{Stable: "m.forget_forced_upon_leave", Write: WriteNone})
