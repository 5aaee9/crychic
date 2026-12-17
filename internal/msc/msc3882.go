// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

// v1.7 added token generation; v1.12 documented the m.get_login_token capability.
var MSC3882 = register(Proposal{Number: 3882, Title: "Allow an existing session to sign in a new session", Status: Released, Spec: mautrix.SpecV17}).amends(spec.ClientAuthenticationLegacyAPI, spec.CapabilitiesMGetLoginTokenCapability)
