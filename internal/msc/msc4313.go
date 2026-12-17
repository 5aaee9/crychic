// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4313 = register(Proposal{Number: 4313, Title: "Require HTML `<ol>` `start` Attribute support", Status: Released, Spec: mautrix.SpecV118}).amends(spec.InstantMessaging)
