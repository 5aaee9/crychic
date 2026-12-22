// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4293 = register(Proposal{Number: 4293, Title: "Redact on kick/ban", Status: Open}).amends(spec.RoomsRoomMembership, spec.EventsRedactions).uses("MSC4293RedactEvents")

// RedactEvents is the flag on a kick or ban that redacts the target's events.
// The /kick and /ban requests carry it under the same name.
var RedactEvents = MSC4293.define(Name{Stable: "redact_events", Unstable: "org.matrix.msc4293.redact_events", Write: WriteUnstable})
