// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4480 = register(Proposal{Number: 4480, Title: "Sliding Sync Extension: Sticky Events", Status: Open}).amends(spec.StickyEvents)

// SlidingStickyEvents is the sliding sync extension that delivers sticky
// events outside the timeline. Its unstable form keeps MSC4354's prefix.
var SlidingStickyEvents = MSC4480.define(Name{Stable: "sticky_events", Unstable: "org.matrix.msc4354.sticky_events", Write: WriteUnstable})
