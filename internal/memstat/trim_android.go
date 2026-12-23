// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build android

package memstat

import (
	"sync"

	"github.com/ebitengine/purego"
)

// mallopt options from bionic's malloc.h.
const (
	mPurge    = -101 // API 28, Crychic's minimum.
	mPurgeAll = -104 // API 34; slower, examines every page.
)

var mallopt = sync.OnceValue(func() func(option, value int32) int32 {
	libc, err := purego.Dlopen("libc.so", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	var fn func(option, value int32) int32
	purego.RegisterLibFunc(&fn, libc, "mallopt")
	return fn
})

// trimNativeHeap asks bionic's allocator to return free pages. Older
// releases reject M_PURGE_ALL with 0, so it falls back to M_PURGE.
func trimNativeHeap() bool {
	fn := mallopt()
	if fn == nil {
		return false
	}
	return fn(mPurgeAll, 0) == 1 || fn(mPurge, 0) == 1
}
