// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4406 = register(Proposal{Number: 4406, Title: "`M_SENDER_IGNORED` error code", Status: Open}).amends(spec.IgnoringUsers)

var SenderIgnored = MSC4406.define(Name{Stable: "M_SENDER_IGNORED", Unstable: "UK.TIMEDOUT.MSC4406.SENDER_IGNORED", Write: WriteNone})
