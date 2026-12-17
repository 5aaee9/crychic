// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/spec"
)

var MSC4284 = register(Proposal{Number: 4284, Title: "Policy Servers", Status: Released, Spec: mautrix.SpecV118}).amends(spec.PolicyServers)

var (
	// RoomPolicy is the state event type naming a room's policy server.
	// Rooms set up before the proposal was released carry the unstable
	// form.
	RoomPolicy = MSC4284.define(Name{RoomState: RoomStateEmptyKey, Stable: event.StateRoomPolicy.Type, Unstable: "org.matrix.msc4284.policy", Write: WriteStable})
	// PolicyServerDiscovery is the well-known suffix where a policy server
	// publishes its signing key.
	PolicyServerDiscovery = MSC4284.define(Name{Stable: ".well-known/matrix/policy_server", Unstable: ".well-known/matrix/org.matrix.msc4284.policy_server"})
)
