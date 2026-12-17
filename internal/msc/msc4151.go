// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4151 = register(Proposal{Number: 4151, Title: "Reporting rooms (Client-Server API)", Status: Released, Spec: mautrix.SpecV113}).amends(spec.ReportingContent)
