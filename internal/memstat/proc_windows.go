// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build windows

package memstat

import (
	"syscall"
	"unsafe"
)

// processMemoryCountersEx mirrors PROCESS_MEMORY_COUNTERS_EX from psapi.h.
type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

var (
	modKernel32              = syscall.NewLazyDLL("kernel32.dll")
	procGetProcessMemoryInfo = modKernel32.NewProc("K32GetProcessMemoryInfo")
)

func readProcessMemory() ProcessMemory {
	if procGetProcessMemoryInfo.Find() != nil {
		return ProcessMemory{}
	}
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return ProcessMemory{}
	}
	var pmc processMemoryCountersEx
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	r1, _, _ := procGetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	)
	if r1 == 0 {
		return ProcessMemory{}
	}
	pm := ProcessMemory{
		RSS:          uint64(pmc.WorkingSetSize),
		PrivateUsage: uint64(pmc.PrivateUsage),
	}
	switch {
	case pm.PrivateUsage > 0:
		pm.Primary = pm.PrivateUsage
		pm.Available = true
	case pm.RSS > 0:
		pm.Primary = pm.RSS
		pm.Available = true
	}
	return pm
}

func trimNativeHeap() bool { return false }
