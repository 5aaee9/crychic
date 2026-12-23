// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android

package applog

import (
	"fmt"

	"golang.org/x/sys/unix"

	"crychic/internal/sysprop"
)

// collectPlatformSnapshot reports the release with its API level and build
// ID, such as "14 (API 34, UP1A.231005.007)". The caller supplies the device
// model from nsgo.
func collectPlatformSnapshot() platformSnapshot {
	var p platformSnapshot
	if release := sysprop.Get("ro.build.version.release"); release != "" {
		p.osVersion = fmt.Sprintf("%s (API %s, %s)", release, sysprop.Get("ro.build.version.sdk"), sysprop.Get("ro.build.id"))
	}
	var u unix.Utsname
	if unix.Uname(&u) == nil {
		p.kernel = unix.ByteSliceToString(u.Release[:])
	}
	return p
}

func collectPlatformRuntimeLibs() []RuntimeLib {
	return nil
}
