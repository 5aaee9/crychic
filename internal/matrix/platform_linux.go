// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package matrix

import "maunium.net/go/mautrix"

const (
	pushAppID                mautrix.PusherAppID = "moe.crychic.linux"
	initialDeviceDisplayName string              = "Crychic Desktop"
)
