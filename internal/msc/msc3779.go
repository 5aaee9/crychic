// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3779 = register(Proposal{Number: 3779, Title: "\"Owned\" State Events", Status: Abandoned}).amends(spec.RoomsPermissions)

// UserStateRoomVersion prefixes the experimental room versions in which a
// state key equal to a user ID belongs to that user.
var UserStateRoomVersion = MSC3779.define(Name{Unstable: "org.matrix.msc3779"})
