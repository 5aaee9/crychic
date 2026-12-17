// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4440 = register(Proposal{Number: 4440, Title: "Profile Biography via Global Profiles", Status: Open}).amends(spec.UserDataProfiles)

// Biography is the profile field holding the user's biography.
var Biography = MSC4440.define(Name{Stable: "m.biography", Unstable: "gay.fomx.biography", Write: WriteUnstable})
