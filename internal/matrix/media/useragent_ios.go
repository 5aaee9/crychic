// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build ios

package media

import "syscall"

// currentPlatform reads hw.machine, which names the device ("iPhone15,2") on
// iOS, where hw.model holds the board ("D73AP").
func currentPlatform() platformInfo {
	model, _ := syscall.Sysctl("hw.machine")
	version, _ := syscall.Sysctl("kern.osproductversion")
	return platformInfo{model: model, os: "iOS", osVersion: version}
}
