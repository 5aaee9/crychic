// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC2723 = register(Proposal{Number: 2723, Title: "Forwarded message metadata", Status: Open})

// ForwardedMetadata is the content key naming where a forwarded message came
// from. It carries no copy of the original content.
var ForwardedMetadata = Name{MSC: MSC2723, Unstable: "com.famedly.app.forwarded"}
