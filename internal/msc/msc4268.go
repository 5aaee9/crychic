// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4268 = register(Proposal{Number: 4268, Title: "Sharing room keys for past messages", Status: Released, Spec: mautrix.SpecV119}).amends(spec.E2EESharingKeysBetweenUsers).uses(
	"KeySourceBundle", "SharedHistory", "RoomKeyBundle", "OnRoomKeyBundle", "RoomKeyBundleEventContent", "DownloadRoomKeyBundle", "ImportRoomKeyBundleFrom", "SendRoomKeyBundle", "ErrNoEligibleBundleDevices",
)
