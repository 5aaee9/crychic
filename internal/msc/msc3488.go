// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3488 = register(Proposal{Number: 3488, Title: "Extending events with location data", Status: Open}).amends(spec.InstantMessaging)

var (
	// Location is the content block of a shared location.
	Location = MSC3488.define(Name{Stable: "m.location", Unstable: "org.matrix.msc3488.location"})
	// Asset is the content block saying what a location belongs to.
	Asset = MSC3488.define(Name{Stable: "m.asset", Unstable: "org.matrix.msc3488.asset"})
	// PinAsset is the asset type of a location other than the sender's own.
	PinAsset = MSC3488.define(Name{Stable: "m.pin", Write: WriteNone})
)
