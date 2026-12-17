// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3757 = register(Proposal{Number: 3757, Title: "Restricting who can overwrite a state event", Status: Abandoned}).amends(spec.RoomsPermissions)

// OwnedStateRoomVersion prefixes the experimental room versions in which a
// state key starting with a user ID belongs to that user.
var OwnedStateRoomVersion = MSC3757.define(Name{Unstable: "org.matrix.msc3757"})
