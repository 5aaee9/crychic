// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin

package memstat

import (
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	taskVMInfoFlavor    = 22 // TASK_VM_INFO in <mach/task_info.h>
	taskVMInfoRev1Count = 38 // TASK_VM_INFO_REV1_COUNT (152 / sizeof(uint32))
)

// taskVMInfoRev1 matches struct task_vm_info through phys_footprint (rev1)
// in XNU osfmk/mach/task_info.h. Every field through phys_footprint is
// naturally aligned so #pragma pack(4) and Go 64-bit layout match identically.
type taskVMInfoRev1 struct {
	VirtualSize               uint64
	RegionCount               int32
	PageSize                  int32
	ResidentSize              uint64
	ResidentSizePeak          uint64
	Device                    uint64
	DevicePeak                uint64
	Internal                  uint64
	InternalPeak              uint64
	External                  uint64
	ExternalPeak              uint64
	Reusable                  uint64
	ReusablePeak              uint64
	PurgeableVolatilePmap     uint64
	PurgeableVolatileResident uint64
	PurgeableVolatileVirtual  uint64
	Compressed                uint64
	CompressedPeak            uint64
	CompressedLifetime        uint64
	PhysFootprint             uint64
}

var (
	darwinOnce       sync.Once
	darwinTaskSelfFn func() uint32
	darwinTaskInfoFn func(targetTask uint32, flavor uint32, info unsafe.Pointer, count *uint32) int32
)

func initDarwinMach() {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return
	}
	selfSym, err := purego.Dlsym(lib, "task_self_trap")
	if err != nil || selfSym == 0 {
		return
	}
	infoSym, err := purego.Dlsym(lib, "task_info")
	if err != nil || infoSym == 0 {
		return
	}
	purego.RegisterFunc(&darwinTaskSelfFn, selfSym)
	purego.RegisterFunc(&darwinTaskInfoFn, infoSym)
}

func readProcessMemory() ProcessMemory {
	darwinOnce.Do(initDarwinMach)
	if darwinTaskSelfFn == nil || darwinTaskInfoFn == nil {
		return ProcessMemory{}
	}
	var info taskVMInfoRev1
	count := uint32(unsafe.Sizeof(info) / 4)
	if count != taskVMInfoRev1Count {
		return ProcessMemory{}
	}
	if kr := darwinTaskInfoFn(darwinTaskSelfFn(), taskVMInfoFlavor, unsafe.Pointer(&info), &count); kr != 0 {
		return ProcessMemory{}
	}
	pm := ProcessMemory{
		RSS:        info.ResidentSize,
		Footprint:  info.PhysFootprint,
		Compressed: info.Compressed,
	}
	switch {
	case pm.Footprint > 0:
		pm.Primary = pm.Footprint
		pm.Available = true
	case pm.RSS > 0:
		pm.Primary = pm.RSS
		pm.Available = true
	}
	return pm
}

func trimNativeHeap() bool { return false }
