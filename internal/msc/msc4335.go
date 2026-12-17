// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4335 = register(Proposal{Number: 4335, Title: "M_USER_LIMIT_EXCEEDED error code", Status: Released, Spec: mautrix.SpecV118}).amends(spec.APIStandardsStandardErrorResponse)

var UserLimitExceeded = MSC4335.define(Name{Stable: "M_USER_LIMIT_EXCEEDED", Write: WriteNone})
