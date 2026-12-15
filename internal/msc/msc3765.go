// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC3765 = register(Proposal{Number: 3765, Title: "Rich text in room topics", Status: Released, Spec: mautrix.SpecV115})

// RichRoomTopic is the extensible content block of an m.room.topic event.
var RichRoomTopic = MSC3765.define(Name{Stable: "m.topic", Write: WriteNone})
