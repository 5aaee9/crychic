// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC4274 = register(Proposal{Number: 4274, Title: "Inline media galleries via msgtypes", Status: Open}).
	uses("MsgUnstableGallery", "UnstableGalleryItems", "UnstableGalleryItemType")
