// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4221 = register(Proposal{Number: 4221, Title: "Room Banners", Status: Open}).amends(spec.InstantMessaging)

// RoomBanner is the state event type naming a room's banner image.
var RoomBanner = MSC4221.define(Name{RoomState: RoomStateEmptyKey, Stable: "m.room.banner", Unstable: "page.codeberg.everypizza.room.banner", Write: WriteUnstable})
