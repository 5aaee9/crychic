// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4143 = register(Proposal{Number: 4143, Title: "MatrixRTC – Real-time communication over Matrix", Status: Unreleased})

var (
	// RTCSlot is the room state event type that opens a room's call slot.
	RTCSlot = MSC4143.define(Name{Stable: "m.rtc.slot", Unstable: "org.matrix.msc4143.rtc.slot"})
	// RTCEndpoint is the unstable endpoint prefix.
	RTCEndpoint = MSC4143.define(Name{Unstable: "org.matrix.msc4143"})

	// MatrixRTCFeature is the /versions flag of the unstable endpoints.
	MatrixRTCFeature = MSC4143.adopt(mautrix.FeatureUnstableMatrixRTC)
	// MatrixRTCStableFeature is the /versions flag of the stable endpoints.
	MatrixRTCStableFeature = MSC4143.feature("org.matrix.msc4143.stable")
)
