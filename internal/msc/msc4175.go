// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4175 = register(Proposal{Number: 4175, Title: "Profile field for user time zone", Status: Released, Spec: mautrix.SpecV116}).amends(spec.UserDataProfiles)

var ProfileTimeZone = MSC4175.define(Name{Stable: "m.tz", Write: WriteStable})
