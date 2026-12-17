// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3401 = register(Proposal{Number: 3401, Title: "Native Group VoIP Signalling", Status: Abandoned}).amends(spec.MatrixRTC)

// CallMember is the room state event type of a call membership in the
// dialect Element Call and Element X still write.
var CallMember = MSC3401.define(Name{RoomState: RoomStateAnyKey, Unstable: "org.matrix.msc3401.call.member"})
