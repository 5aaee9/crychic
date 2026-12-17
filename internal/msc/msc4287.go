// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

import (
	"maunium.net/go/mautrix"

	"crychic/internal/spec"
)

var MSC4287 = register(Proposal{Number: 4287, Title: "Sharing key backup preference between clients", Status: Released, Spec: mautrix.SpecV119}).amends(spec.E2EESharingKeysBetweenDevices)

// KeyBackup is the global account data type holding the key backup choice.
// The unstable form, which Element clients use, records the opposite:
// {"disabled": bool} rather than {"enabled": bool}.
var KeyBackup = MSC4287.define(Name{Stable: "m.key_backup", Unstable: "m.org.matrix.custom.backup_disabled", Write: WriteBoth, Keep: "element"})
