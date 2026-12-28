// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4604 = register(Proposal{Number: 4604, Title: "Buttons in messages", Status: Open}).amends(spec.InstantMessaging).
	uses("MSC4604Buttons")
