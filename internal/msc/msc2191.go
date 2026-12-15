// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC2191 = register(Proposal{Number: 2191, Title: "Markup for mathematical messages", Status: Released, Spec: mautrix.SpecV111})

// MathsFormats advertises the math formatting feature derived from HTML
// in message bodies.
var MathsFormats = MSC2191.define(Name{Stable: "math", Write: WriteNone})
