// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4144 = register(Proposal{Number: 4144, Title: "Per-message profiles", Status: Open}).amends(spec.InstantMessaging).uses("BeeperPerMessageProfile")

// PerMessageProfile is the content key of the profile a message is sent with.
var PerMessageProfile = MSC4144.define(Name{Stable: "m.per_message_profile", Unstable: "com.beeper.per_message_profile"})
