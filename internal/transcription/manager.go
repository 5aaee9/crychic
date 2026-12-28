// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"context"
	"encoding/json/v2"
	"errors"
	"strings"
	"sync"
	"time"
)

const (
	defaultTranscriptionTimeout = 5 * time.Minute
	maxConcurrentTranscriptions = 1
)

// Transcriber runs audio transcription for a Request. *Runtime implements it.
type Transcriber interface {
	TranscribeFile(ctx context.Context, catalog *Catalog, req Request) (Result, error)
}

type transcriptionTask struct {
	key     CacheKey
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	waiters int
	result  Result
	err     error

	updateMu sync.Mutex
	updates  []func(Result)
}

func (t *transcriptionTask) addUpdate(fn func(Result)) {
	if fn == nil {
		return
	}
	t.updateMu.Lock()
	t.updates = append(t.updates, fn)
	t.updateMu.Unlock()
}

func (t *transcriptionTask) broadcast(partial Result) {
	t.updateMu.Lock()
	callbacks := make([]func(Result), len(t.updates))
	copy(callbacks, t.updates)
	t.updateMu.Unlock()
	for _, fn := range callbacks {
		fn(cloneResult(partial))
	}
}

// Manager coordinates voice message transcription requests with task
// coalescing, bounded concurrency, in-memory caching, and optional persistent
// disk caching.
type Manager struct {
	catalog *Catalog
	runtime Transcriber
	slots   chan struct{}

	mu             sync.Mutex
	tasks          map[MessageRef]*transcriptionTask
	cache          resultCache
	store          CacheStore
	persistEnabled bool
	retention      time.Duration
	timeout        time.Duration
}

// NewManager creates a transcription Manager backed by catalog and rt.
func NewManager(catalog *Catalog, rt Transcriber) *Manager {
	return &Manager{
		catalog: catalog,
		runtime: rt,
		slots:   make(chan struct{}, maxConcurrentTranscriptions),
		tasks:   make(map[MessageRef]*transcriptionTask),
		cache:   make(resultCache),
	}
}

// SetCache configures persistent disk caching (off by default) and retention.
func (m *Manager) SetCache(persistEnabled bool, retention time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.persistEnabled = persistEnabled
	m.retention = retention
	clear(m.cache)
}

// SetCacheStore attaches an optional persistent CacheStore for the active account.
func (m *Manager) SetCacheStore(store CacheStore) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.store = store
}

// ClearCache discards both in-memory and persisted transcriptions.
func (m *Manager) ClearCache() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	clear(m.cache)
	if m.store != nil {
		m.store.ClearTranscriptions()
	}
}

// Invalidate cancels in-flight work and removes cached transcriptions for ref.
func (m *Manager) Invalidate(ref MessageRef) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if task := m.tasks[ref]; task != nil {
		m.cancelTaskLocked(ref, task)
	}
	for key := range m.cache {
		if key.RoomID == ref.RoomID && key.EventID == ref.EventID {
			delete(m.cache, key)
		}
	}
	if m.store != nil {
		m.store.DeleteMessageTranscriptions(ref.RoomID, ref.EventID)
	}
}

// InvalidateRoom cancels work and clears cached transcriptions for a room.
func (m *Manager) InvalidateRoom(roomID string) {
	if m == nil || roomID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for ref, task := range m.tasks {
		if ref.RoomID == roomID {
			m.cancelTaskLocked(ref, task)
		}
	}
	for key := range m.cache {
		if key.RoomID == roomID {
			delete(m.cache, key)
		}
	}
	if m.store != nil {
		_ = m.store.DeleteRoomTranscriptions(roomID)
	}
}

// Close cancels all pending tasks and clears in-memory cached transcriptions.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for ref, task := range m.tasks {
		m.cancelTaskLocked(ref, task)
	}
	clear(m.cache)
}

// SetTimeout sets the per-task transcription timeout.
func (m *Manager) SetTimeout(timeout time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.timeout = timeout
}

// Cached returns a cached result for (ref, req) if present in memory or the
// enabled persistent store, without starting inference.
func (m *Manager) Cached(ref MessageRef, req Request) (Result, bool) {
	if m == nil || ref.RoomID == "" || ref.EventID == "" {
		return Result{}, false
	}
	key := m.cacheKey(ref, req)
	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if res, ok := m.cache.get(key, now); ok {
		return cloneResult(res), true
	}
	if m.persistEnabled && m.store != nil {
		if payload, expires, ok := m.store.GetTranscription(key.StorageKey(), now); ok {
			var persisted Result
			if json.Unmarshal(payload, &persisted) == nil && strings.TrimSpace(persisted.Text) != "" {
				m.cache.putWithExpiry(key, persisted, now, expires)
				return cloneResult(persisted), true
			}
		}
	}
	return Result{}, false
}

// Transcribe transcribes the voice message identified by ref, sharing an active
// task among callers requesting the same inputs.
func (m *Manager) Transcribe(ctx context.Context, ref MessageRef, req Request) (Result, error) {
	if m == nil || m.runtime == nil {
		return Result{}, &Error{Kind: ErrorUnavailable, Err: errors.New("transcription manager not configured")}
	}
	if ref.RoomID == "" || ref.EventID == "" {
		return Result{}, &Error{Kind: ErrorInvalidRequest, Err: errors.New("room and event IDs are required")}
	}
	if req.AudioPath == "" {
		return Result{}, &Error{Kind: ErrorInvalidRequest, Err: errors.New("audio path is required")}
	}

	task, cached, err := m.joinTask(ctx, ref, req)
	if task == nil {
		return cached, err
	}
	select {
	case <-ctx.Done():
	case <-task.ctx.Done():
	case <-task.done:
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.leaveTaskLocked(ref, task)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if m.tasks[ref] != task {
		return Result{}, context.Canceled
	}
	select {
	case <-task.done:
		return cloneResult(task.result), task.err
	default:
		return Result{}, task.ctx.Err()
	}
}

func (m *Manager) cacheKey(ref MessageRef, req Request) CacheKey {
	rev := DefaultRevision
	if m.catalog != nil {
		rev = m.catalog.Revision()
	}
	return CacheKey{
		RoomID:          ref.RoomID,
		EventID:         ref.EventID,
		FileKey:         req.FileKey,
		Revision:        rev,
		Language:        strings.TrimSpace(req.Language),
		PreferredScript: strings.TrimSpace(req.PreferredScript),
		Beam:            req.Beam,
		FormatVersion:   FormatVersion,
	}
}

func (m *Manager) joinTask(ctx context.Context, ref MessageRef, req Request) (*transcriptionTask, Result, error) {
	key := m.cacheKey(ref, req)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, Result{}, err
	}
	if prev := m.tasks[ref]; prev != nil {
		if prev.key == key {
			prev.waiters++
			prev.addUpdate(req.OnUpdate)
			return prev, Result{}, nil
		}
		m.cancelTaskLocked(ref, prev)
	}
	now := time.Now()
	if res, ok := m.cache.get(key, now); ok {
		return nil, cloneResult(res), nil
	}
	if m.persistEnabled && m.store != nil {
		if payload, expires, ok := m.store.GetTranscription(key.StorageKey(), now); ok {
			var persisted Result
			if json.Unmarshal(payload, &persisted) == nil && strings.TrimSpace(persisted.Text) != "" {
				m.cache.putWithExpiry(key, persisted, now, expires)
				return nil, cloneResult(persisted), nil
			}
		}
	}

	timeout := m.timeout
	if timeout <= 0 {
		timeout = defaultTranscriptionTimeout
	}
	taskCtx, cancel := context.WithTimeout(context.Background(), timeout)
	task := &transcriptionTask{
		key:     key,
		ctx:     taskCtx,
		cancel:  cancel,
		done:    make(chan struct{}),
		waiters: 1,
	}
	task.addUpdate(req.OnUpdate)
	m.tasks[ref] = task

	runReq := req
	runReq.OnUpdate = task.broadcast
	go m.runTask(ref, task, runReq)
	return task, Result{}, nil
}

func (m *Manager) runTask(ref MessageRef, task *transcriptionTask, req Request) {
	// Deferred calls run in reverse: done closes before cancel, so a waiter
	// woken by task.ctx always sees the finished result.
	defer task.cancel()
	defer close(task.done)

	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-task.ctx.Done():
		task.err = task.ctx.Err()
		return
	}

	res, err := m.runtime.TranscribeFile(task.ctx, m.catalog, req)

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tasks[ref] != task {
		task.err = context.Canceled
		return
	}
	task.result = res
	task.err = err
	if err == nil && strings.TrimSpace(res.Text) != "" {
		now := time.Now()
		retention := m.retention
		if retention <= 0 {
			retention = defaultCacheRetention
		}
		expires := now.Add(retention)
		stored := cloneResult(res)
		m.cache.putWithExpiry(task.key, stored, now, expires)
		if m.persistEnabled && m.store != nil {
			if payload, marshalErr := json.Marshal(stored); marshalErr == nil {
				m.store.PutTranscription(task.key.StorageKey(), ref.RoomID, ref.EventID, payload, expires, now)
			}
		}
	}
}

func (m *Manager) leaveTaskLocked(ref MessageRef, task *transcriptionTask) {
	task.waiters--
	if task.waiters <= 0 && m.tasks[ref] == task {
		m.cancelTaskLocked(ref, task)
	}
}

func (m *Manager) cancelTaskLocked(ref MessageRef, task *transcriptionTask) {
	if m.tasks[ref] == task {
		delete(m.tasks, ref)
	}
	task.cancel()
}
