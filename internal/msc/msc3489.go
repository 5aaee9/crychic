// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3489 = register(Proposal{Number: 3489, Title: "Sharing streams of location data with history", Status: Open}).amends(spec.InstantMessaging)

// Beacon is the event type of one location update in a live share.
var Beacon = MSC3489.define(Name{Stable: "m.beacon", Unstable: "org.matrix.msc3489.beacon"})
