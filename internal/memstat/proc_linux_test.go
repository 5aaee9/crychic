// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package memstat

import "testing"

func TestParseSmapsRollup(t *testing.T) {
	raw := []byte(`55a123400000-7fff98765000 ---p 00000000 00:00 0 [rollup]
Rss:              120000 kB
Pss:               95000 kB
Private_Dirty:     88000 kB
Swap:               2048 kB
SwapPss:            1024 kB
`)
	pm := parseSmapsRollup(raw)
	if !pm.Available {
		t.Fatal("expected Available=true")
	}
	if pm.Primary != 95000*1024 || pm.PSS != 95000*1024 || pm.RSS != 120000*1024 || pm.PrivateDirty != 88000*1024 || pm.Swap != 1024*1024 {
		t.Fatalf("unexpected smaps_rollup parse: %+v", pm)
	}
}

func TestParseProcStatusFallback(t *testing.T) {
	raw := []byte(`Name:	crychic
VmRSS:	   64000 kB
VmSwap:	     512 kB
`)
	pm := parseProcStatus(raw)
	if !pm.Available {
		t.Fatal("expected Available=true")
	}
	if pm.Primary != 64000*1024 || pm.RSS != 64000*1024 || pm.PSS != 0 || pm.Swap != 512*1024 {
		t.Fatalf("unexpected status parse: %+v", pm)
	}
}
