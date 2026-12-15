// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "maunium.net/go/mautrix"

var MSC4289 = register(Proposal{Number: 4289, Title: "Explicitly privilege room creators", Status: Released, Spec: mautrix.SpecV116}).uses("AdditionalCreators")
