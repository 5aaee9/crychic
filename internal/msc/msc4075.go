// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4075 = register(Proposal{Number: 4075, Title: "MatrixRTC invites and notifications", Status: Open}).amends(spec.MatrixRTC)

var (
	// RTCInvite is the event type that invites to a call. Its unstable form
	// keeps the name of an earlier draft.
	RTCInvite = MSC4075.define(Name{Stable: "m.rtc.invite", Unstable: "org.matrix.msc4075.rtc.notification"})
	// RTCDecline is the event type that declines an invite. Its unstable form
	// comes from MSC4310, which this proposal absorbed.
	RTCDecline = MSC4075.define(Name{Stable: "m.rtc.decline", Unstable: "org.matrix.msc4310.rtc.decline"})
	// CallIntent is the content key of a call's intent, such as audio only.
	CallIntent = MSC4075.define(Name{Stable: "m.call.intent", Write: WriteStable})
)
