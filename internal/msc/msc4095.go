// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4095 = register(Proposal{Number: 4095, Title: "Bundled URL previews", Status: Accepted}).amends(spec.ContentRepository).uses("BeeperLinkPreview", "BeeperLinkPreviews")

// URLPreviews is the content key of the link previews a sender bundles.
// Crychic sends the unstable form through mautrix's BeeperLinkPreviews.
var URLPreviews = MSC4095.define(Name{Stable: "m.url_previews", Unstable: "com.beeper.linkpreviews", Write: WriteUnstable})
