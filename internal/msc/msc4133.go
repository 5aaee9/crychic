// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4133 = register(Proposal{Number: 4133, Title: "Extending User Profile API with Key:Value Pairs", Status: Released, Spec: mautrix.SpecV116}).amends(spec.UserDataProfiles, spec.CapabilitiesMProfileFieldsCapability)

// ProfileFieldsCapability is the capability that says which profile fields
// the account may set.
var ProfileFieldsCapability = MSC4133.define(Name{Stable: "m.profile_fields", Unstable: "uk.tcpip.msc4133.profile_fields"})

// ProfileFieldsFeature and ProfileFieldsStableFeature are the /versions
// flags of custom profile fields, which the stable one also implies for
// Matrix v1.16 servers.
var (
	ProfileFieldsFeature       = MSC4133.adopt(mautrix.FeatureUnstableProfileFields)
	ProfileFieldsStableFeature = MSC4133.adopt(mautrix.FeatureArbitraryProfileFields)
)
