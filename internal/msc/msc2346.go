// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC2346 = register(Proposal{Number: 2346, Title: "Bridge information state event", Status: Open}).amends(spec.Rooms).uses("StateHalfShotBridge")
