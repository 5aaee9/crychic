// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC3916 = register(Proposal{Number: 3916, Title: "Authentication for media", Status: Released, Spec: mautrix.SpecV111}).amends(spec.ContentRepository)

// AuthenticatedMediaFeature is the versions flag of the authenticated
// media endpoints under the client API.
var AuthenticatedMediaFeature = MSC3916.adopt(mautrix.FeatureAuthenticatedMedia)

// AuthenticatedMedia is the endpoint prefix of the authenticated media
// repository.
var AuthenticatedMedia = MSC3916.define(Name{Stable: "_matrix/client/v1/media", Write: WriteNone})
