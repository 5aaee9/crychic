// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC2732 = register(Proposal{Number: 2732, Title: "Olm fallback keys", Status: Released, Spec: mautrix.SpecV12}).amends(spec.E2EEKeyDistribution).uses("HandleOTKCountsAndFallbackKeys")

// FallbackKeys is the key-upload field holding the fallback key that
// clients claim when one-time keys run out.
var FallbackKeys = MSC2732.define(Name{Stable: "fallback_keys", Write: WriteNone})
