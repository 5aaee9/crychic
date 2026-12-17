// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4323 = register(Proposal{Number: 4323, Title: "User suspension & locking endpoints", Status: Released, Spec: mautrix.SpecV118}).amends(spec.ClientAuthenticationAccountModeration, spec.ServerAdministration)

var (
	// AccountModerationFeature is the unstable versions flag of the
	// account suspension and locking endpoints.
	AccountModerationFeature = MSC4323.adopt(mautrix.FeatureUnstableAccountModeration)
	// AccountModerationStableFeature is the stable versions flag of the
	// account suspension and locking endpoints.
	AccountModerationStableFeature = MSC4323.adopt(mautrix.FeatureStableAccountModeration)
	// AccountModerationUnstable is the unstable endpoint prefix of the
	// account suspension and locking endpoints.
	AccountModerationUnstable = MSC4323.define(Name{Unstable: "uk.timedout.msc4323", Write: WriteNone})
	// AccountModeration is the stable endpoint prefix of the account
	// suspension and locking endpoints.
	AccountModeration = MSC4323.define(Name{Stable: "_matrix/client/v1/admin", Write: WriteNone})
)
