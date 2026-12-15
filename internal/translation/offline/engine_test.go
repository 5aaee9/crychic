// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	bergamot "github.com/AvrovaDonz2026/bergamot-go"
)

type fakeEngineBackend struct {
	translateFn func(from, to string, texts []string) ([]*bergamot.Result, error)
	closed      atomic.Int32
}

func (f *fakeEngineBackend) TranslateBatch(from, to string, texts []string) ([]*bergamot.Result, error) {
	if f.translateFn != nil {
		return f.translateFn(from, to, texts)
	}
	out := make([]*bergamot.Result, len(texts))
	for i, text := range texts {
		out[i] = &bergamot.Result{Text: "[" + from + "->" + to + "] " + text}
	}
	return out, nil
}

func (f *fakeEngineBackend) Close() {
	f.closed.Add(1)
}

func TestDefaultWorkersClamping(t *testing.T) {
	if got := defaultWorkers(1); got != 1 {
		t.Fatalf("defaultWorkers(1) = %d, want 1", got)
	}
	if got := defaultWorkers(4); got != 2 {
		t.Fatalf("defaultWorkers(4) = %d, want 2", got)
	}
	if got := defaultWorkers(32); got != 4 {
		t.Fatalf("defaultWorkers(32) = %d, want 4", got)
	}
}

func TestRuntimeLazyInitIdleUnloadAndNormalization(t *testing.T) {
	var creates atomic.Int32
	var unloadCh = make(chan struct{}, 4)
	var backends []*fakeEngineBackend

	rt := NewRuntime(RuntimeConfig{
		ModelsDir:   t.TempDir(),
		IdleTimeout: 30 * time.Millisecond,
		Workers:     2,
		newBackend: func(string, int) (engineBackend, error) {
			creates.Add(1)
			b := &fakeEngineBackend{}
			backends = append(backends, b)
			return b, nil
		},
		onIdleUnload: func() {
			unloadCh <- struct{}{}
		},
	})
	defer rt.Close()

	// Whitespace-only input should not instantiate the backend.
	out, err := rt.TranslateBatch(context.Background(), "en", "ja", []string{"  ", ""})
	if err != nil || !slices.Equal(out, []string{"  ", ""}) {
		t.Fatalf("whitespace TranslateBatch = %v, %v", out, err)
	}
	if creates.Load() != 0 {
		t.Fatalf("backend created for whitespace input")
	}

	// Real call creates backend and normalizes halfwidth katakana.
	out, err = rt.TranslateBatch(context.Background(), "ja", "en", []string{"", "ﾊﾛｰﾜｰﾙﾄﾞ"})
	if err != nil {
		t.Fatalf("TranslateBatch failed: %v", err)
	}
	if !slices.Equal(out, []string{"", "[ja->en] ハローワールド"}) {
		t.Fatalf("got %q", out)
	}
	if creates.Load() != 1 {
		t.Fatalf("creates = %d, want 1", creates.Load())
	}

	// Wait for idle unload.
	select {
	case <-unloadCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for idle unload")
	}
	if backends[0].closed.Load() != 1 {
		t.Fatalf("first backend closed = %d, want 1", backends[0].closed.Load())
	}

	// Subsequent call lazily recreates backend.
	if _, err := rt.TranslateBatch(context.Background(), "en", "ja", []string{"hello"}); err != nil {
		t.Fatalf("second TranslateBatch failed: %v", err)
	}
	if creates.Load() != 2 {
		t.Fatalf("creates = %d, want 2", creates.Load())
	}
}

func TestRuntimeResetWaitsForInFlightAndCancelReturnsImmediately(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var firstBackend *fakeEngineBackend
	var creates atomic.Int32

	rt := NewRuntime(RuntimeConfig{
		ModelsDir:   t.TempDir(),
		IdleTimeout: time.Minute,
		newBackend: func(string, int) (engineBackend, error) {
			n := creates.Add(1)
			b := &fakeEngineBackend{}
			if n == 1 {
				firstBackend = b
				b.translateFn = func(from, to string, texts []string) ([]*bergamot.Result, error) {
					close(started)
					<-release
					return []*bergamot.Result{{Text: "late"}}, nil
				}
			}
			return b, nil
		},
		onIdleUnload: func() {},
	})

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := rt.TranslateBatch(ctx, "en", "ja", []string{"slow"})
		errCh <- err
	}()

	<-started
	// Reset while call is in flight must not close firstBackend yet.
	rt.Reset()
	if firstBackend.closed.Load() != 0 {
		t.Fatal("Reset closed backend while translation was still in flight")
	}

	// Canceling ctx returns promptly before backend finishes.
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled call err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled TranslateBatch did not return promptly")
	}

	// Unblock backend and verify old instance closes cleanly after finishing.
	close(release)
	rt.Close()
	if firstBackend.closed.Load() != 1 {
		t.Fatalf("firstBackend closed = %d, want 1", firstBackend.closed.Load())
	}
	if _, err := rt.TranslateBatch(context.Background(), "en", "ja", []string{"after close"}); !errors.Is(err, ErrRuntimeClosed) {
		t.Fatalf("TranslateBatch after Close = %v, want ErrRuntimeClosed", err)
	}
	// Close is idempotent.
	rt.Close()
}
