// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package memstat

import (
	"runtime"
	"testing"
)

func TestComputeBreakdown(t *testing.T) {
	const mb = 1 << 20
	rt := RuntimeMemory{
		HeapObjects:  40 * mb,
		HeapUnused:   4 * mb,
		HeapFree:     10 * mb,
		HeapReleased: 30 * mb,
		Stacks:       2 * mb,
		Metadata:     4 * mb,
		Total:        90 * mb,
	}
	if got := rt.Resident(); got != 60*mb {
		t.Fatalf("Resident = %d, want %d", got, 60*mb)
	}

	proc := ProcessMemory{Available: true, Primary: 110 * mb, RSS: 130 * mb, PSS: 110 * mb}
	app := AppMemory{MediaBytes: 12 * mb}
	b := ComputeBreakdown(proc, rt, app)
	if b.MediaCache != 12*mb || b.GoHeapOther != 28*mb || b.GoRuntime != 10*mb || b.GoFree != 10*mb || b.Native != 50*mb || b.Total != 110*mb {
		t.Fatalf("unexpected breakdown: %+v", b)
	}
	if sum := b.MediaCache + b.GoHeapOther + b.GoRuntime + b.GoFree + b.Native; sum != b.Total {
		t.Fatalf("segments sum = %d, want Total %d", sum, b.Total)
	}
}

func TestComputeBreakdownClampsOverflow(t *testing.T) {
	const mb = 1 << 20
	rt := RuntimeMemory{
		HeapObjects: 10 * mb,
		HeapFree:    5 * mb,
		Total:       15 * mb,
	}
	// Media cache transiently larger than HeapObjects, and OS Primary below Go resident.
	proc := ProcessMemory{Available: true, Primary: 8 * mb}
	app := AppMemory{MediaBytes: 25 * mb}
	b := ComputeBreakdown(proc, rt, app)
	if b.MediaCache != 10*mb || b.GoHeapOther != 0 || b.Native != 0 || b.Total != 15*mb {
		t.Fatalf("unexpected clamped breakdown: %+v", b)
	}
}

func TestSamplerSample(t *testing.T) {
	s := NewSampler()
	snap := s.Sample(AppMemory{MediaBytes: 1024})
	if snap.Runtime.HeapObjects == 0 || snap.Runtime.Total == 0 || snap.Runtime.Goroutines <= 0 {
		t.Fatalf("runtime sample missing values: %+v", snap.Runtime)
	}
	if snap.Breakdown.Total == 0 {
		t.Fatalf("breakdown Total = 0: %+v", snap.Breakdown)
	}
	if runtime.GOOS == "linux" && !snap.Process.Available {
		t.Fatalf("expected Linux process memory to be available: %+v", snap.Process)
	}
	_ = TrimNativeHeap()
}
