// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC4459 = register(Proposal{Number: 4459, Title: "Image pack references", Status: Open})

// ImageSourcePacks is the content key mapping the MXC URIs an event uses to
// the room image packs they come from.
var ImageSourcePacks = Name{MSC: MSC4459, Stable: "m.image_source_packs", Unstable: "com.beeper.msc4459.image_source_packs", Write: WriteBoth}
