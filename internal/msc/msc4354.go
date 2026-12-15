// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4354 = register(Proposal{Number: 4354, Title: "Sticky Events", Status: Unreleased})

var (
	// StickyObject is the event key of the sticky object.
	StickyObject = Name{MSC: MSC4354, Stable: "sticky", Unstable: "msc4354_sticky"}
	// StickyKey is the content key that groups sticky events into a map.
	StickyKey = Name{MSC: MSC4354, Stable: "sticky_key", Unstable: "msc4354_sticky_key"}

	// StickyEventsFeature is the /versions flag of sticky events.
	StickyEventsFeature = mautrix.UnstableFeature{UnstableFlag: "org.matrix.msc4354"}
)
