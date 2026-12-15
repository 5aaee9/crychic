// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4140 = register(Proposal{Number: 4140, Title: "Cancellable delayed events", Status: Unreleased})

const delayedEventsPrefix = "org.matrix.msc4140"

var (
	// DelayedEventsCapability carries the account's delayed event limits.
	DelayedEventsCapability = Name{MSC: MSC4140, Stable: "m.delayed_events", Unstable: delayedEventsPrefix + ".delayed_events"}
	// DelayedEventsEndpoint is the unstable endpoint prefix.
	DelayedEventsEndpoint = Name{MSC: MSC4140, Unstable: delayedEventsPrefix}
	// DelayTooLarge is the error code for a delay beyond the server's limit.
	DelayTooLarge = Name{MSC: MSC4140, Stable: "M_DELAY_TOO_LARGE", Unstable: "ORG.MATRIX.MSC4140_DELAY_TOO_LARGE"}

	// DelayedEventsFeature is the /versions flag of the unstable endpoints.
	// Servers on the draft before acceptance advertise it with no capability.
	DelayedEventsFeature = mautrix.UnstableFeature{UnstableFlag: delayedEventsPrefix}
	// DelayedEventsStableFeature is the /versions flag of the stable endpoints.
	DelayedEventsStableFeature = mautrix.UnstableFeature{UnstableFlag: delayedEventsPrefix + ".stable"}
)
