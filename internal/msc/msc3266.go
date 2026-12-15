// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC3266 = register(Proposal{Number: 3266, Title: "Room summary API", Status: Released, Spec: mautrix.SpecV115}).
	uses("UnstableEncryption", "UnstableRoomVersion", "UnstableRoomVersionOld")
