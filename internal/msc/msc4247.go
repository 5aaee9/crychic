// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4247 = register(Proposal{Number: 4247, Title: "User Pronouns", Status: Abandoned}).amends(spec.UserDataProfiles)

// LegacyPronouns is the array-shaped profile field of MSC4247. It is written
// alongside MSC4592 so older clients still show the pronouns. Only the
// unstable form is used for now.
var LegacyPronouns = MSC4247.define(Name{Stable: "m.pronouns", Unstable: "io.fsky.nyx.pronouns", Write: WriteUnstable})
