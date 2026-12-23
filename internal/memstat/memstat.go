// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package memstat samples Go runtime, OS process, and application memory
// metrics without triggering stop-the-world pauses.
package memstat

import (
	"math"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"sync/atomic"
)

// ProcessMemory holds OS-reported physical memory figures for the current
// process. Available is false when the platform or sandbox cannot read them.
type ProcessMemory struct {
	Available    bool
	Primary      uint64 // Primary physical footprint (Linux: PSS/RSS, macOS: phys_footprint, Windows: PrivateUsage/WorkingSet)
	RSS          uint64 // Resident set size
	PSS          uint64 // Linux Proportional Set Size
	PrivateDirty uint64 // Linux Private_Dirty
	PrivateUsage uint64 // Windows private committed bytes
	Footprint    uint64 // macOS phys_footprint
	Compressed   uint64 // macOS compressed memory
	Swap         uint64 // Linux Swap
}

// RuntimeMemory holds Go runtime memory classes read via runtime/metrics.
type RuntimeMemory struct {
	HeapObjects  uint64
	HeapLive     uint64
	HeapGoal     uint64
	HeapUnused   uint64
	HeapFree     uint64
	HeapReleased uint64
	Stacks       uint64
	Metadata     uint64
	Total        uint64
	Limit        uint64 // 0 when no soft memory limit is set
	Goroutines   int
}

// Resident returns Go runtime memory currently backed by physical pages
// (total mapped memory classes minus spans released back to the OS).
func (r RuntimeMemory) Resident() uint64 {
	if r.Total <= r.HeapReleased {
		return 0
	}
	return r.Total - r.HeapReleased
}

// AppMemory holds Crychic-level in-memory cache and state counts.
type AppMemory struct {
	MediaBytes    uint64
	MediaMaxBytes uint64
	MediaItems    int
	MediaMaxItems int
	Accounts      int
	LoadedRooms   int
	TimelineMsgs  int
	HasOffline    bool
	OfflineLoaded bool
}

// Breakdown partitions resident memory into non-overlapping segments whose
// sum equals Total.
type Breakdown struct {
	Total       uint64
	MediaCache  uint64
	GoHeapOther uint64
	GoRuntime   uint64
	GoFree      uint64
	Native      uint64
}

// Snapshot is one combined memory reading.
type Snapshot struct {
	Process   ProcessMemory
	Runtime   RuntimeMemory
	App       AppMemory
	Breakdown Breakdown
}

// ComputeBreakdown splits process, Go runtime, and media cache metrics into
// non-overlapping segments.
func ComputeBreakdown(proc ProcessMemory, rt RuntimeMemory, app AppMemory) Breakdown {
	media := min(app.MediaBytes, rt.HeapObjects)
	goHeapOther := rt.HeapObjects - media
	goRuntime := rt.Stacks + rt.Metadata + rt.HeapUnused
	goFree := rt.HeapFree
	goResident := media + goHeapOther + goRuntime + goFree
	// Guard against unknown future Go memory classes not listed in our buckets.
	if res := rt.Resident(); res > goResident {
		goRuntime += res - goResident
		goResident = res
	}
	var native uint64
	if proc.Available && proc.Primary > goResident {
		native = proc.Primary - goResident
	}
	return Breakdown{
		Total:       goResident + native,
		MediaCache:  media,
		GoHeapOther: goHeapOther,
		GoRuntime:   goRuntime,
		GoFree:      goFree,
		Native:      native,
	}
}

// Metric indices in Sampler.samples.
const (
	mHeapObjects = iota
	mHeapLive
	mHeapGoal
	mHeapUnused
	mHeapFree
	mHeapReleased
	mHeapStacks
	mOSStacks
	mMCacheInuse
	mMCacheFree
	mMSpanInuse
	mMSpanFree
	mMetadataOther
	mProfilingBuckets
	mClassesOther
	mClassesTotal
	mGoMemLimit
	mCount
)

var metricNames = [mCount]string{
	mHeapObjects:      "/memory/classes/heap/objects:bytes",
	mHeapLive:         "/gc/heap/live:bytes",
	mHeapGoal:         "/gc/heap/goal:bytes",
	mHeapUnused:       "/memory/classes/heap/unused:bytes",
	mHeapFree:         "/memory/classes/heap/free:bytes",
	mHeapReleased:     "/memory/classes/heap/released:bytes",
	mHeapStacks:       "/memory/classes/heap/stacks:bytes",
	mOSStacks:         "/memory/classes/os-stacks:bytes",
	mMCacheInuse:      "/memory/classes/metadata/mcache/inuse:bytes",
	mMCacheFree:       "/memory/classes/metadata/mcache/free:bytes",
	mMSpanInuse:       "/memory/classes/metadata/mspan/inuse:bytes",
	mMSpanFree:        "/memory/classes/metadata/mspan/free:bytes",
	mMetadataOther:    "/memory/classes/metadata/other:bytes",
	mProfilingBuckets: "/memory/classes/profiling/buckets:bytes",
	mClassesOther:     "/memory/classes/other:bytes",
	mClassesTotal:     "/memory/classes/total:bytes",
	mGoMemLimit:       "/gc/gomemlimit:bytes",
}

var reclaiming atomic.Bool

// Reclaim collects garbage and returns the free Go heap and, where the C
// allocator can (glibc's malloc_trim on Linux, bionic's M_PURGE on
// Android), its free memory to the OS.
// It blocks for a full collection, so call it off the UI's goroutines; it
// does nothing while another call runs.
func Reclaim() bool {
	if !reclaiming.CompareAndSwap(false, true) {
		return false
	}
	defer reclaiming.Store(false)
	debug.FreeOSMemory()
	trimNativeHeap()
	return true
}

// ReclaimableHeap estimates what Reclaim gives back of the Go heap: the
// memory it keeps resident beyond its live objects.
func ReclaimableHeap() uint64 {
	samples := []metrics.Sample{
		{Name: metricNames[mHeapObjects]},
		{Name: metricNames[mHeapUnused]},
		{Name: metricNames[mHeapFree]},
		{Name: metricNames[mHeapLive]},
	}
	metrics.Read(samples)
	var resident uint64
	for _, s := range samples[:3] {
		resident += s.Value.Uint64()
	}
	if live := samples[3].Value.Uint64(); resident > live {
		return resident - live
	}
	return 0
}

// Sampler reuses its runtime/metrics sample slice across reads to avoid
// per-tick heap allocations.
type Sampler struct {
	mu      sync.Mutex
	samples [mCount]metrics.Sample
}

// NewSampler creates a Sampler ready to take periodic snapshots.
func NewSampler() *Sampler {
	s := &Sampler{}
	for i, name := range metricNames {
		s.samples[i].Name = name
	}
	return s
}

// Sample reads Go runtime and OS process memory metrics and combines them
// with app.
func (s *Sampler) Sample(app AppMemory) Snapshot {
	rt := s.readRuntime()
	proc := readProcessMemory()
	return Snapshot{
		Process:   proc,
		Runtime:   rt,
		App:       app,
		Breakdown: ComputeBreakdown(proc, rt, app),
	}
}

func (s *Sampler) readRuntime() RuntimeMemory {
	s.mu.Lock()
	defer s.mu.Unlock()

	metrics.Read(s.samples[:])
	u := func(i int) uint64 {
		if s.samples[i].Value.Kind() != metrics.KindUint64 {
			return 0
		}
		return s.samples[i].Value.Uint64()
	}
	limit := u(mGoMemLimit)
	if limit >= math.MaxInt64 {
		limit = 0
	}
	return RuntimeMemory{
		HeapObjects:  u(mHeapObjects),
		HeapLive:     u(mHeapLive),
		HeapGoal:     u(mHeapGoal),
		HeapUnused:   u(mHeapUnused),
		HeapFree:     u(mHeapFree),
		HeapReleased: u(mHeapReleased),
		Stacks:       u(mHeapStacks) + u(mOSStacks),
		Metadata: u(mMCacheInuse) + u(mMCacheFree) +
			u(mMSpanInuse) + u(mMSpanFree) +
			u(mMetadataOther) + u(mProfilingBuckets) + u(mClassesOther),
		Total:      u(mClassesTotal),
		Limit:      limit,
		Goroutines: runtime.NumGoroutine(),
	}
}
