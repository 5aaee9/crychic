// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !android && !ios && !darwin && !linux && !windows

package matrix

import "maunium.net/go/mautrix"

const (
	pushAppID                mautrix.PusherAppID = "moe.crychic.desktop"
	initialDeviceDisplayName string              = "Crychic Desktop"
)
