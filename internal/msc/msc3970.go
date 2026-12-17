// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC3970 = register(Proposal{Number: 3970, Title: "Scope transaction IDs to devices", Status: Released, Spec: mautrix.SpecV17}).amends(spec.APIStandardsTransactionIdentifiers)
