// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4592 = register(Proposal{Number: 4592, Title: "Extensible User Pronouns", Status: Open}).amends(spec.UserDataProfiles)

// Pronouns is the profile field holding a user's pronouns summary. It is also
// allowed in m.room.member events, where it applies only to that room. Only
// the unstable form is read and written for now.
var Pronouns = MSC4592.define(Name{Stable: "m.pronouns", Unstable: "com.girlkisserwx.pronouns", Write: WriteUnstable})
