// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4423 = register(Proposal{Number: 4423, Title: "Undefine order of room directory", Status: Released, Spec: mautrix.SpecV119}).amends(spec.RoomsPublishedRoomDirectory)
