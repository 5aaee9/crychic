// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4175 = register(Proposal{Number: 4175, Title: "Profile field for user time zone", Status: Released, Spec: mautrix.SpecV116})

var ProfileTimeZone = MSC4175.define(Name{Stable: "m.tz", Write: WriteStable})
