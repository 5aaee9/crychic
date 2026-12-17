// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4356 = register(Proposal{Number: 4356, Title: "Recently used emoji", Status: Released, Spec: mautrix.SpecV118}).amends(spec.RecentlyUsedEmoji)

var RecentEmoji = MSC4356.define(Name{Stable: "m.recent_emoji", Write: WriteStable})
