// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC2191 = register(Proposal{Number: 2191, Title: "Markup for mathematical messages", Status: Released, Spec: mautrix.SpecV111}).amends(spec.InstantMessaging)
