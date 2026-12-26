// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin && !ios

package matrix

import "maunium.net/go/mautrix"

const (
	pushAppID                mautrix.PusherAppID = "moe.crychic.macos"
	initialDeviceDisplayName string              = "Crychic Desktop"
)
