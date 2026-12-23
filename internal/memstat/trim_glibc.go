// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package memstat

import (
	"sync"

	"github.com/ebitengine/purego"
)

var (
	mallocTrimOnce sync.Once
	mallocTrimSym  uintptr
)

func resolveMallocTrim() uintptr {
	mallocTrimOnce.Do(func() {
		if sym, err := purego.Dlsym(purego.RTLD_DEFAULT, "malloc_trim"); err == nil && sym != 0 {
			mallocTrimSym = sym
			return
		}
		if libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL); err == nil {
			if sym, err := purego.Dlsym(libc, "malloc_trim"); err == nil && sym != 0 {
				mallocTrimSym = sym
			}
		}
	})
	return mallocTrimSym
}

func trimNativeHeap() bool {
	sym := resolveMallocTrim()
	if sym == 0 {
		return false
	}
	r, _, _ := purego.SyscallN(sym, 0)
	return int32(r) != 0
}
