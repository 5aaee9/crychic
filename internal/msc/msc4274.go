// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix/event"

	"crychic/internal/spec"
)

var MSC4274 = register(Proposal{Number: 4274, Title: "Inline media galleries via msgtypes", Status: Open}).amends(spec.InstantMessaging).
	uses("MsgUnstableGallery", "UnstableGalleryItems", "UnstableGalleryItemType")

// Gallery is the msgtype of a message carrying several media items. Crychic
// sends the unstable form through mautrix's MsgUnstableGallery.
var Gallery = MSC4274.define(Name{Stable: "m.gallery", Unstable: string(event.MsgUnstableGallery), Write: WriteUnstable})
