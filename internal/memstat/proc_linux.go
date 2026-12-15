// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package memstat

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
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
