// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC2815 = register(Proposal{Number: 2815, Title: "Proposal to allow room moderators to view redacted event content", Status: Open}).amends(spec.EventsRedactions).uses("GetUnredactedEventContent")

var ViewRedactedContentFeature = MSC2815.adopt(mautrix.FeatureViewRedactedContent)
