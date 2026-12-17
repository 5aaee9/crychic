// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC2723 = register(Proposal{Number: 2723, Title: "Forwarded message metadata", Status: Open}).amends(spec.InstantMessaging)

// ForwardedMetadata is the content key naming where a forwarded message came
// from. It carries no copy of the original content.
var ForwardedMetadata = MSC2723.define(Name{Unstable: "com.famedly.app.forwarded"})
