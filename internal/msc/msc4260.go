// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4260 = register(Proposal{Number: 4260, Title: "Reporting users (Client-Server API)", Status: Released, Spec: mautrix.SpecV114}).amends(spec.ReportingContent)
