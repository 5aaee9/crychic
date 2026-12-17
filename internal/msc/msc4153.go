// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4153 = register(Proposal{Number: 4153, Title: "Exclude non-cross-signed devices", Status: Released, Spec: mautrix.SpecV118}).amends(spec.E2EE).uses("SendKeysMinTrust", "ShareKeysMinTrust", "TrustStateCrossSignedUntrusted")
