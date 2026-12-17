// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4459 = register(Proposal{Number: 4459, Title: "Image pack references", Status: Open}).amends(spec.ImagePacks)

// ImageSourcePacks is the content key mapping the MXC URIs an event uses to
// the room image packs they come from.
var ImageSourcePacks = MSC4459.define(Name{Stable: "m.image_source_packs", Unstable: "com.beeper.msc4459.image_source_packs", Write: WriteBoth})
