// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package memstat

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

func readProcessMemory() ProcessMemory {
	if raw, err := os.ReadFile("/proc/self/smaps_rollup"); err == nil {
		if pm := parseSmapsRollup(raw); pm.Available {
			return pm
		}
	}
	if raw, err := os.ReadFile("/proc/self/status"); err == nil {
		return parseProcStatus(raw)
	}
	return ProcessMemory{}
}

func parseSmapsRollup(raw []byte) ProcessMemory {
	var pm ProcessMemory
	var swapPss uint64
	hasSwapPss := false
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		k, v, ok := parseProcKBLine(sc.Text())
		if !ok {
			continue
		}
		switch k {
		case "Rss":
			pm.RSS = v
		case "Pss":
			pm.PSS = v
		case "Private_Dirty":
			pm.PrivateDirty = v
		case "Swap":
			pm.Swap = v
		case "SwapPss":
			swapPss = v
			hasSwapPss = true
		}
	}
	if hasSwapPss && swapPss > 0 {
		pm.Swap = swapPss
	}
	switch {
	case pm.PSS > 0:
		pm.Primary = pm.PSS
		pm.Available = true
	case pm.RSS > 0:
		pm.Primary = pm.RSS
		pm.Available = true
	}
	return pm
}

func parseProcStatus(raw []byte) ProcessMemory {
	var pm ProcessMemory
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		k, v, ok := parseProcKBLine(sc.Text())
		if !ok {
			continue
		}
		switch k {
		case "VmRSS":
			pm.RSS = v
		case "VmSwap":
			pm.Swap = v
		}
	}
	if pm.RSS > 0 {
		pm.Primary = pm.RSS
		pm.Available = true
	}
	return pm
}

func parseProcKBLine(line string) (string, uint64, bool) {
	key, rest, ok := strings.Cut(line, ":")
	if !ok {
		return "", 0, false
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", 0, false
	}
	n, err := strconv.ParseUint(fields[0], 10, 64)
	if err != nil {
		return "", 0, false
	}
	if len(fields) > 1 && fields[1] == "kB" {
		n *= 1024
	}
	return strings.TrimSpace(key), n, true
}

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
