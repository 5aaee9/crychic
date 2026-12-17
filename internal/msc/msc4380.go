// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4380 = register(Proposal{Number: 4380, Title: "Invite blocking", Status: Released, Spec: mautrix.SpecV118}).amends(spec.InvitePermission)

var InvitePermissionConfig = MSC4380.define(Name{Stable: "m.invite_permission_config", Write: WriteStable})

var InviteBlocked = MSC4380.define(Name{Stable: "M_INVITE_BLOCKED", Write: WriteNone})
