// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix/event"

	"crychic/internal/spec"
)

var MSC3381 = register(Proposal{Number: 3381, Title: "Polls (mk II)", Status: Accepted}).amends(spec.InstantMessaging).uses("EventUnstablePollStart", "EventUnstablePollResponse", "EventUnstablePollEnd")

// Poll event types. Senders use the unstable types in current room versions
// and the stable ones only where extensible events are supported. The
// unstable types double as the content keys of their blocks.
var (
	PollStart    = MSC3381.define(Name{Stable: "m.poll.start", Unstable: event.EventUnstablePollStart.Type})
	PollResponse = MSC3381.define(Name{Stable: "m.poll.response", Unstable: event.EventUnstablePollResponse.Type})
	PollEnd      = MSC3381.define(Name{Stable: "m.poll.end", Unstable: event.EventUnstablePollEnd.Type})

	// PollContent is the content key of a poll start's poll.
	PollContent = MSC3381.define(Name{Stable: "m.poll", Unstable: event.EventUnstablePollStart.Type})
	// PollSelections is the content key of a stable response's answer IDs.
	// An unstable response keeps them under "answers" in its block.
	PollSelections = MSC3381.define(Name{Stable: "m.selections"})
	// PollResults is the content key of a stable poll end's vote counts.
	PollResults = MSC3381.define(Name{Stable: "m.poll.results"})

	// PollDisclosed and PollUndisclosed are the poll kinds: whether voters
	// see the results before the poll ends.
	PollDisclosed   = MSC3381.define(Name{Stable: "m.disclosed", Unstable: "org.matrix.msc3381.poll.disclosed"})
	PollUndisclosed = MSC3381.define(Name{Stable: "m.undisclosed", Unstable: "org.matrix.msc3381.poll.undisclosed"})
)
