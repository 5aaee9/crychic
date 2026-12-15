// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
)

var MSC4284 = register(Proposal{Number: 4284, Title: "Policy Servers", Status: Released, Spec: mautrix.SpecV118})

var (
	// PolicyRuleRoom is the state event type of a room moderation rule.
	PolicyRuleRoom = MSC4284.define(Name{Stable: event.StatePolicyRoom.Type, Write: WriteNone})
	// PolicyRuleServer is the state event type of a server moderation rule.
	PolicyRuleServer = MSC4284.define(Name{Stable: event.StatePolicyServer.Type, Write: WriteNone})
	// PolicyRuleUser is the state event type of a user moderation rule.
	PolicyRuleUser = MSC4284.define(Name{Stable: event.StatePolicyUser.Type, Write: WriteNone})
	// RoomPolicy is the state event type naming a room's policy server.
	RoomPolicy = MSC4284.define(Name{Stable: event.StateRoomPolicy.Type, Write: WriteNone})
	// PolicyServerDiscovery is the well-known suffix of policy server
	// discovery.
	PolicyServerDiscovery = MSC4284.define(Name{Stable: ".well-known/matrix/policy_server", Write: WriteNone})
)
