// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package supervise

import (
	"context"
	"testing"
	"time"

	"crychic/internal/backoff"
)

var quick = backoff.Policy{Min: time.Millisecond, Max: 4 * time.Millisecond}

func TestLoopRestartsAfterPanic(t *testing.T) {
	runs := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		Loop(t.Context(), "test", quick, func(context.Context) {
			runs++
			if runs < 3 {
				panic("boom")
			}
		})
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Loop did not return after fn returned normally")
	}
	if runs != 3 {
		t.Fatalf("fn ran %d times, want 3", runs)
	}
}

func TestLoopStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Loop(ctx, "test", backoff.Policy{Min: time.Hour, Max: time.Hour}, func(context.Context) {
			panic("boom")
		})
	}()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Loop kept waiting to restart after its context ended")
	}
}
