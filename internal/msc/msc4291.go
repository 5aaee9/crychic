// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4291 = register(Proposal{Number: 4291, Title: "Room IDs as hashes of the create event", Status: Released, Spec: mautrix.SpecV116}).amends(spec.RoomV12ClientConsiderations)
