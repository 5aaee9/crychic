// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC1767 = register(Proposal{Number: 1767, Title: "Extensible event types & fallback in Matrix (v2)", Status: Accepted})

var (
	// ExtensibleText is the content key of a list of text representations,
	// each a {"mimetype", "body"} object.
	ExtensibleText = Name{MSC: MSC1767, Stable: "m.text", Unstable: "org.matrix.msc1767.message"}
	// PlainText is the unstable shorthand for a single text/plain body.
	PlainText = Name{MSC: MSC1767, Unstable: "org.matrix.msc1767.text"}
)
