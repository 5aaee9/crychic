// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4293 = register(Proposal{Number: 4293, Title: "Redact on kick/ban", Status: Open}).amends(spec.RoomsRoomMembership).uses("MSC4293RedactEvents")
