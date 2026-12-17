// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC2666 = register(Proposal{Number: 2666, Title: "Get rooms in common with another user", Status: Released, Spec: mautrix.SpecV119}).amends(spec.MutualRooms)

// MutualRoomsFeature and MutualRoomsStableFeature are the /versions flags of
// the mutual rooms endpoint, which the stable one also implies for Matrix
// v1.19 servers.
var (
	MutualRoomsFeature       = MSC2666.adopt(mautrix.FeatureUnstableMutualRooms)
	MutualRoomsStableFeature = MSC2666.adopt(mautrix.FeatureStableMutualRooms)
)
