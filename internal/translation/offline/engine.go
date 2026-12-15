// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	bergamot "github.com/AvrovaDonz2026/bergamot-go"
)

const (
	defaultIdleTimeout = 2 * time.Minute
	minWorkers         = 1
	maxWorkers         = 4
)

// ErrRuntimeClosed is returned when translating on a closed Runtime.
var ErrRuntimeClosed = errors.New("offline: runtime closed")

type engineBackend interface {
	TranslateBatch(from, to string, texts []string) ([]*bergamot.Result, error)
	Close()
}

// RuntimeConfig configures the lazy in-process bergamot-go Runtime.
type RuntimeConfig struct {
	ModelsDir   string
	IdleTimeout time.Duration
	Workers     int

	// Test hooks; production callers leave these nil.
	newBackend   func(modelsDir string, workers int) (engineBackend, error)
	onIdleUnload func()
}

type managedEngine struct {
	backend  engineBackend
	inFlight int
	retired  bool
}

// Runtime manages a lazily initialized bergamot-go Engine in-process with
// idle unloading and safe replacement on model install or removal.
type Runtime struct {
	modelsDir    string
	idleTimeout  time.Duration
	workers      int
	newBackend   func(modelsDir string, workers int) (engineBackend, error)
	onIdleUnload func()

	mu        sync.Mutex
	closed    bool
	current   *managedEngine
	idleTimer *time.Timer
	wg        sync.WaitGroup
}

// NewRuntime creates a Runtime that loads bergamot-go lazily on first use.
func NewRuntime(cfg RuntimeConfig) *Runtime {
	workers := cfg.Workers
	if workers <= 0 {
		workers = defaultWorkers(runtime.NumCPU())
	}
	idleTimeout := cfg.IdleTimeout
	if idleTimeout == 0 {
		idleTimeout = defaultIdleTimeout
	}
	newBackend := cfg.newBackend
	if newBackend == nil {
		newBackend = func(modelsDir string, workers int) (engineBackend, error) {
			return bergamot.New(bergamot.Config{
				ModelsDir:    modelsDir,
				AutoDownload: false,
				Workers:      workers,
			})
		}
	}
	onIdleUnload := cfg.onIdleUnload
	if onIdleUnload == nil {
		onIdleUnload = func() {
			runtime.GC()
			debug.FreeOSMemory()
		}
	}
	return &Runtime{
		modelsDir:    cfg.ModelsDir,
		idleTimeout:  idleTimeout,
		workers:      workers,
		newBackend:   newBackend,
		onIdleUnload: onIdleUnload,
	}
}

func defaultWorkers(cpus int) int {
	return min(maxWorkers, max(minWorkers, cpus/2))
}

// TranslateBatch translates texts from normalized source to target language.
// Empty or whitespace-only entries are returned verbatim without running inference.
func (r *Runtime) TranslateBatch(ctx context.Context, from, to string, texts []string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(texts) == 0 {
		return nil, nil
	}

	out := make([]string, len(texts))
	nonEmptyIdx := make([]int, 0, len(texts))
	nonEmptyTexts := make([]string, 0, len(texts))
	for i, text := range texts {
		if strings.TrimSpace(text) == "" {
			out[i] = text
			continue
		}
		nonEmptyIdx = append(nonEmptyIdx, i)
		nonEmptyTexts = append(nonEmptyTexts, NormalizeInput(text))
	}
	if len(nonEmptyTexts) == 0 {
		return out, nil
	}

	inst, err := r.acquire()
	if err != nil {
		return nil, err
	}

	type batchOutcome struct {
		results []*bergamot.Result
		err     error
	}
	done := make(chan batchOutcome, 1)
	go func() {
		defer r.release(inst)
		results, err := inst.backend.TranslateBatch(from, to, nonEmptyTexts)
		done <- batchOutcome{results: results, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case outcome := <-done:
		if outcome.err != nil {
			return nil, outcome.err
		}
		if len(outcome.results) != len(nonEmptyTexts) {
			return nil, fmt.Errorf("offline: unexpected translation result count %d, want %d", len(outcome.results), len(nonEmptyTexts))
		}
		for i, res := range outcome.results {
			if res == nil {
				return nil, errors.New("offline: engine returned nil result")
			}
			out[nonEmptyIdx[i]] = res.Text
		}
		return out, nil
	}
}

// Loaded reports whether an in-process translation engine is currently
// loaded in memory.
func (r *Runtime) Loaded() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current != nil
}

// Reset detaches the active engine so newly installed or removed models take
// effect on the next translation. In-flight calls finish safely before the old
// engine is closed.
func (r *Runtime) Reset() {
	var toClose engineBackend

	r.mu.Lock()
	r.stopIdleTimerLocked()
	if r.current != nil {
		inst := r.current
		r.current = nil
		inst.retired = true
		if inst.inFlight == 0 {
			toClose = inst.backend
		}
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
		r.onIdleUnload()
	}
}

// Close prevents new translations, waits for in-flight calls to complete, and
// closes any active engine. Safe to call multiple times.
func (r *Runtime) Close() {
	var toClose engineBackend

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		r.wg.Wait()
		return
	}
	r.closed = true
	r.stopIdleTimerLocked()
	if r.current != nil {
		inst := r.current
		r.current = nil
		inst.retired = true
		if inst.inFlight == 0 {
			toClose = inst.backend
		}
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
	}
	r.wg.Wait()
}

func (r *Runtime) acquire() (*managedEngine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed {
		return nil, ErrRuntimeClosed
	}
	r.stopIdleTimerLocked()
	if r.current == nil {
		backend, err := r.newBackend(r.modelsDir, r.workers)
		if err != nil {
			return nil, err
		}
		r.current = &managedEngine{backend: backend}
	}
	inst := r.current
	inst.inFlight++
	r.wg.Add(1)
	return inst, nil
}

func (r *Runtime) release(inst *managedEngine) {
	var toClose engineBackend
	var freeMem bool

	r.mu.Lock()
	inst.inFlight--
	if inst.retired && inst.inFlight == 0 {
		toClose = inst.backend
		freeMem = !r.closed
	} else if !inst.retired && inst == r.current && inst.inFlight == 0 && r.idleTimeout > 0 {
		r.idleTimer = time.AfterFunc(r.idleTimeout, r.handleIdle)
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
		if freeMem {
			r.onIdleUnload()
		}
	}
	r.wg.Done()
}

func (r *Runtime) handleIdle() {
	var toClose engineBackend

	r.mu.Lock()
	if r.current != nil && r.current.inFlight == 0 {
		inst := r.current
		r.current = nil
		r.idleTimer = nil
		inst.retired = true
		toClose = inst.backend
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
		r.onIdleUnload()
	}
}

func (r *Runtime) stopIdleTimerLocked() {
	if r.idleTimer != nil {
		r.idleTimer.Stop()
		r.idleTimer = nil
	}
}
