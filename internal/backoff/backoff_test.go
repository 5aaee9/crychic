// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package backoff

import (
	"testing"
	"time"
)

func TestDelayDoublesAndCaps(t *testing.T) {
	p := Policy{Min: time.Second, Max: 10 * time.Second}
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 10 * time.Second, 10 * time.Second}
	for attempt, w := range want {
		if got := p.delay(attempt, 0.5); got != w {
			t.Errorf("attempt %d: got %v, want %v", attempt, got, w)
		}
	}
	if got := p.delay(1000, 0.5); got != 10*time.Second {
		t.Errorf("huge attempt: got %v, want the cap", got)
	}
	if got := p.delay(-1, 0.5); got != time.Second {
		t.Errorf("negative attempt: got %v, want Min", got)
	}
}

func TestDelayJitterStaysInRange(t *testing.T) {
	p := Policy{Min: time.Second, Max: time.Minute, Jitter: 0.2}
	if got := p.delay(0, 0); got != 800*time.Millisecond {
		t.Errorf("low draw: got %v", got)
	}
	if got := p.delay(0, 0.999999); got > 1200*time.Millisecond || got < 1199*time.Millisecond {
		t.Errorf("high draw: got %v", got)
	}
	for i := 0; i < 100; i++ {
		if got := p.Delay(3); got < 6400*time.Millisecond || got > 9600*time.Millisecond {
			t.Fatalf("Delay(3) = %v, outside 8s ±20%%", got)
		}
	}
}
