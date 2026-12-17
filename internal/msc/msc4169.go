// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4169 = register(Proposal{Number: 4169, Title: "Backwards-compatible redaction sending using `/send`", Status: Released, Spec: mautrix.SpecV118}).amends(spec.EventsRedactions)

// RedactViaSendFeature is the versions flag for sending redactions as
// ordinary events through the send endpoint.
var RedactViaSendFeature = MSC4169.adopt(mautrix.FeatureRedactSendAsEvent)
