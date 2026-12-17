// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4186 = register(Proposal{Number: 4186, Title: "Simplified Sliding Sync", Status: Accepted}).amends(spec.EventsSyncing)

// SlidingSyncEndpoint is the unstable endpoint prefix, which servers also
// advertise as a /versions flag. When a spec release contains MSC4186, set
// Status and Spec and add the stable path, so /versions selects the endpoint.
var SlidingSyncEndpoint = MSC4186.define(Name{Unstable: "org.matrix.simplified_msc3575"})

// SlidingSyncFeature is the /versions flag of the unstable endpoint.
var SlidingSyncFeature = MSC4186.feature(SlidingSyncEndpoint.Unstable)
