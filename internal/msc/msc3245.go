// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC3245 = register(Proposal{Number: 3245, Title: "Voice messages (using extensible events)", Status: Open}).amends(spec.InstantMessaging).uses("MSC3245Voice")

// Voice is the content key whose presence marks an m.audio message as a
// voice message.
var Voice = MSC3245.define(Name{Unstable: "org.matrix.msc3245.voice", Write: WriteUnstable})
