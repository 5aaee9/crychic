// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix/event"

var MSC3381 = register(Proposal{Number: 3381, Title: "Polls (mk II)", Status: Accepted}).uses("EventUnstablePollStart", "EventUnstablePollResponse", "EventUnstablePollEnd")

// Poll event types. Senders use the unstable types in current room versions
// and the stable ones only where extensible events are supported. The
// unstable types double as the content keys of their blocks.
var (
	PollStart    = MSC3381.define(Name{Stable: "m.poll.start", Unstable: event.EventUnstablePollStart.Type})
	PollResponse = MSC3381.define(Name{Stable: "m.poll.response", Unstable: event.EventUnstablePollResponse.Type})
	PollEnd      = MSC3381.define(Name{Stable: "m.poll.end", Unstable: event.EventUnstablePollEnd.Type})

	// PollDisclosed and PollUndisclosed are the poll kinds: whether voters
	// see the results before the poll ends.
	PollDisclosed   = MSC3381.define(Name{Stable: "m.disclosed", Unstable: "org.matrix.msc3381.poll.disclosed"})
	PollUndisclosed = MSC3381.define(Name{Stable: "m.undisclosed", Unstable: "org.matrix.msc3381.poll.undisclosed"})
)
