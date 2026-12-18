// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "testing"

func TestMediaManagerMemoryStatsAndClear(t *testing.T) {
	t.Parallel()
	mm := NewMediaManager(nil, nil)
	mm.SetMemoryLimits(10, 4096)
	mm.storeMem("a", &MediaImage{Still: make([]byte, 512)})
	mm.storeMem("b", &MediaImage{Still: make([]byte, 1024)})

	st := mm.MemoryStats()
	if st.Bytes != 1536 || st.MaxBytes != 4096 || st.Items != 2 || st.MaxItems != 10 {
		t.Fatalf("MemoryStats = %+v, want Bytes=1536 MaxBytes=4096 Items=2 MaxItems=10", st)
	}

	mm.ClearMemoryCache()
	st = mm.MemoryStats()
	if st.Bytes != 0 || st.Items != 0 || st.MaxBytes != 4096 || st.MaxItems != 10 {
		t.Fatalf("MemoryStats after clear = %+v, want empty usage with limits intact", st)
	}
}
