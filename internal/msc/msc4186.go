// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4186 = register(Proposal{Number: 4186, Title: "Simplified Sliding Sync", Status: Accepted})

// SlidingSyncEndpoint is the unstable endpoint prefix, which servers also
// advertise as a /versions flag.
var SlidingSyncEndpoint = Name{MSC: MSC4186, Unstable: "org.matrix.simplified_msc3575"}

// SlidingSyncFeature is the /versions flag of the unstable endpoint.
var SlidingSyncFeature = mautrix.UnstableFeature{UnstableFlag: SlidingSyncEndpoint.Unstable}
