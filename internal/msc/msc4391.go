// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import "crychic/internal/spec"

var MSC4391 = register(Proposal{Number: 4391, Title: "Simplified in-room bot commands", Status: Open}).amends(spec.InstantMessaging).
	uses("StateMSC4391BotCommand", "MSC4391BotCommandInput", "MSC4391BotCommand")
