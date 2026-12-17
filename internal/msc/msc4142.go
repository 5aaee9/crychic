// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4142 = register(Proposal{Number: 4142, Title: "Remove unintentional intentional mentions in replies", Status: Released, Spec: mautrix.SpecV116}).amends(spec.UserAndRoomMentions, spec.RichRepliesMentioningTheRepliedToUser)
