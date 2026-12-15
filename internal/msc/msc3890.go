// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package msc

var MSC3890 = register(Proposal{Number: 3890, Title: "Remotely silence local notifications", Status: Open})

// LocalNotificationSettings prefixes the global account data type that
// holds a device's notification switch; the device ID follows it.
var LocalNotificationSettings = Name{
	MSC:      MSC3890,
	Stable:   "m.local_notification_settings.",
	Unstable: "org.matrix.msc3890.local_notification_settings.",
	// Element Web reads the stable form and Element iOS the unstable one.
	Write: WriteBoth,
}
