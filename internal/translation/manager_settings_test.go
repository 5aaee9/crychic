// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestManagerCachePolicyAndExplicitRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
			calls++
			return testResult(request, "hello"), nil
		}}
		manager := selectedManager(t, provider)
		manager.SetCache(true, time.Second)
		request := helloRequest()
		for range 2 {
			if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
				t.Fatal(err)
			}
		}
		if calls != 1 {
			t.Fatalf("cached calls = %d", calls)
		}
		time.Sleep(time.Second)
		if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
			t.Fatal(err)
		}
		if calls != 2 {
			t.Fatal("custom retention was ignored")
		}
		manager.Invalidate(testMessage)
		if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
			t.Fatal(err)
		}
		if calls != 3 {
			t.Fatal("refresh reused cached result")
		}
		manager.SetCache(false, 0)
		for range 2 {
			if _, err := manager.Translate(t.Context(), testMessage, request); err != nil {
				t.Fatal(err)
			}
		}
		if calls != 5 {
			t.Fatal("disabled cache reused result")
		}
		manager.Close()
		_, err := manager.Translate(t.Context(), testMessage, request)
		requireErrorKind(t, err, ErrorUnavailable)
	})
}

func TestManagerCustomDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := &testProvider{id: "model", translate: func(ctx context.Context, _ Request) (Result, error) { <-ctx.Done(); return Result{}, ctx.Err() }}
		manager := selectedManager(t, provider)
		manager.SetTimeout(2 * defaultTranslationTimeout)
		started := time.Now()
		_, err := manager.Translate(t.Context(), testMessage, helloRequest())
		if err != context.DeadlineExceeded || time.Since(started) != 2*defaultTranslationTimeout {
			t.Fatalf("deadline = %v after %v", err, time.Since(started))
		}
	})
}

