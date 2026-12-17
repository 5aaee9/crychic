// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC1767 = register(Proposal{Number: 1767, Title: "Extensible event types & fallback in Matrix (v2)", Status: Accepted}).amends(spec.Events).uses("MSC1767Message", "MSC1767Audio")

var (
	// ExtensibleText is the content key of a list of text representations,
	// each a {"mimetype", "body"} object.
	ExtensibleText = MSC1767.define(Name{Stable: "m.text", Unstable: "org.matrix.msc1767.message"})
	// PlainText is the unstable shorthand for a single text/plain body.
	PlainText = MSC1767.define(Name{Unstable: "org.matrix.msc1767.text"})
	// Audio is the content key of an audio block: its duration in
	// milliseconds and its waveform.
	Audio = MSC1767.define(Name{Unstable: "org.matrix.msc1767.audio", Write: WriteUnstable})
)
