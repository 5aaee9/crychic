// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix/event"

	"crychic/internal/spec"
)

var MSC3230 = register(Proposal{Number: 3230, Title: "Spaces top level order", Status: Open}).amends(spec.Spaces)

// SpaceOrder is the room account data type that orders top-level spaces.
var SpaceOrder = MSC3230.define(Name{Stable: "m.space_order", Unstable: event.AccountDataSpaceOrder.Type, Write: WriteUnstable})
