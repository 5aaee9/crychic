// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4553 = register(Proposal{Number: 4553, Title: "Forwarded messages", Status: Open}).amends(spec.InstantMessaging)

// Forwarded is the content key of a forward's object.
var Forwarded = MSC4553.define(Name{Stable: "m.forwarded", Unstable: "org.matrix.msc4553.forwarded", Write: WriteUnstable})
