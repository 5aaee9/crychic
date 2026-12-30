// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	defaultTranslationTimeout = 15 * time.Second
	maxConcurrentTranslations = 4
	temporaryRetryDelay       = 250 * time.Millisecond
)

// ProviderSelection identifies the configured provider and its cache variant.
type ProviderSelection struct {
	ID            string
	Model         string
	PromptVersion string
}

type MessageRef struct {
	RoomID  string
	EventID string
}

// Manager coordinates translations for the currently selected provider.
type Manager struct {
	registry Registry
	slots    chan struct{}

	mutex         sync.Mutex
	selection     ProviderSelection
	provider      Provider
	tasks         map[MessageRef]*translationTask
	cache         resultCache
	store         CacheStore
	cacheDisabled bool
	retention     time.Duration
	timeout       time.Duration
}

type translationTask struct {
	key     CacheKey
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	waiters int
	result  Result
	err     error
}

func NewManager(registry Registry) *Manager {
	return &Manager{
		registry: registry,
		slots:    make(chan struct{}, maxConcurrentTranslations),
		tasks:    make(map[MessageRef]*translationTask),
		cache:    make(resultCache),
	}
}

// SelectProvider invalidates existing work and cached results, including when
// reselecting an ID after changing its configuration in the registry.
func (manager *Manager) SelectProvider(selection ProviderSelection) error {
	provider, found := manager.registry.Provider(selection.ID)
	if !found {
		return &Error{Kind: ErrorUnavailable, ProviderID: selection.ID}
	}

	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	for message, task := range manager.tasks {
		manager.cancelTask(message, task)
	}
	clear(manager.cache)
	manager.selection = selection
	manager.provider = provider
	return nil
}

// Translate shares a task among callers requesting the same message and inputs.
// A changed request for the same message supersedes the previous task. Canceling
// an individual caller leaves the task running while another caller needs it.
func (manager *Manager) Translate(ctx context.Context, message MessageRef, request Request) (Result, error) {
	if err := request.Validate(); err != nil {
		return Result{}, err
	}
	if message.RoomID == "" || message.EventID == "" {
		return Result{}, &Error{Kind: ErrorInvalidRequest, Err: errors.New("room and event IDs are required")}
	}

	task, cached, err := manager.joinTask(ctx, message, request)
	if task == nil {
		return cached, err
	}
	select {
	case <-ctx.Done():
	case <-task.ctx.Done():
	case <-task.done:
	}

	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	defer manager.leaveTask(message, task)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if manager.tasks[message] != task {
		return Result{}, context.Canceled
	}
	select {
	case <-task.done:
		return cloneResult(task.result), task.err
	default:
		return Result{}, task.ctx.Err()
	}
}

// TranslateText translates an ad-hoc request without an associated Matrix event
// or cache entry, sharing the selected provider, timeout, and concurrency slots.
func (manager *Manager) TranslateText(ctx context.Context, request Request) (Result, error) {
	if err := request.Validate(); err != nil {
		return Result{}, err
	}
	manager.mutex.Lock()
	if err := ctx.Err(); err != nil {
		manager.mutex.Unlock()
		return Result{}, err
	}
	provider := manager.provider
	timeout := manager.timeout
	manager.mutex.Unlock()
	if provider == nil {
		return Result{}, &Error{Kind: ErrorUnavailable}
	}
	if timeout == 0 {
		timeout = defaultTranslationTimeout
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request.Segments = slices.Clone(request.Segments)
	result, err := manager.translate(reqCtx, provider, request)
	if err != nil {
		return Result{}, err
	}
	return cloneResult(result), nil
}

func (manager *Manager) joinTask(ctx context.Context, message MessageRef, request Request) (*translationTask, Result, error) {
	key := CacheKey{
		RoomID:      message.RoomID,
		EventID:     message.EventID,
		TextHash:    HashSegments(request.Segments),
		ContextHash: sha256.Sum256([]byte(request.Context)),
		Languages:   request.Languages,
		Format:      request.Format,
	}
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, Result{}, err
	}
	if manager.provider == nil {
		return nil, Result{}, &Error{Kind: ErrorUnavailable}
	}
	key.ProviderID = manager.selection.ID
	key.Model = manager.selection.Model
	key.PromptVersion = manager.selection.PromptVersion

	if previous := manager.tasks[message]; previous != nil {
		if previous.key == key {
			previous.waiters++
			return previous, Result{}, nil
		}
		manager.cancelTask(message, previous)
	}
	now := time.Now()
	if !manager.cacheDisabled {
		if result, found := manager.cache.get(key, now); found {
			return nil, cloneResult(result), nil
		}
		if manager.store != nil {
			if payload, expires, ok := manager.store.GetTranslation(key.StorageKey(), now); ok {
				var persisted Result
				if json.Unmarshal(payload, &persisted) == nil && persisted.ValidateAgainst(request) == nil {
					manager.cache.putWithExpiry(key, persisted, now, expires)
					return nil, cloneResult(persisted), nil
				}
			}
		}
	}

	// The task has its own deadline and lives until its last caller leaves.
	timeout := manager.timeout
	if timeout == 0 {
		timeout = defaultTranslationTimeout
	}
	taskCtx, cancel := context.WithTimeout(context.Background(), timeout)
	task := &translationTask{key: key, ctx: taskCtx, cancel: cancel, done: make(chan struct{}), waiters: 1}
	manager.tasks[message] = task
	request.Segments = slices.Clone(request.Segments)
	go manager.runTask(message, task, manager.provider, request)
	return task, Result{}, nil
}

func (manager *Manager) leaveTask(message MessageRef, task *translationTask) {
	task.waiters--
	if task.waiters == 0 && manager.tasks[message] == task {
		manager.cancelTask(message, task)
	}
}

func (manager *Manager) cancelTask(message MessageRef, task *translationTask) {
	delete(manager.tasks, message)
	task.cancel()
}

func (manager *Manager) runTask(message MessageRef, task *translationTask, provider Provider, request Request) {
	result, err := manager.translate(task.ctx, provider, request)
	manager.mutex.Lock()
	defer manager.mutex.Unlock()
	defer task.cancel()
	if manager.tasks[message] != task {
		return
	}
	if ctxErr := task.ctx.Err(); ctxErr != nil {
		err = ctxErr
	}
	if err == nil {
		task.result = cloneResult(result)
		if !manager.cacheDisabled {
			now := time.Now()
			retention := manager.retention
			if retention == 0 {
				retention = cacheRetention
			}
			expires := now.Add(retention)
			manager.cache.putWithExpiry(task.key, task.result, now, expires)
			if manager.store != nil {
				if encoded, encodeErr := json.Marshal(task.result); encodeErr == nil {
					manager.store.PutTranslation(task.key.StorageKey(), message.RoomID, message.EventID, encoded, expires, now)
				}
			}
		}
	}
	task.err = err
	close(task.done)
}

func (manager *Manager) translate(ctx context.Context, provider Provider, request Request) (Result, error) {
	select {
	case manager.slots <- struct{}{}:
		defer func() { <-manager.slots }()
	case <-ctx.Done():
		return Result{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if request.Format == TextHTML {
		var translateTagged func(context.Context, Request) (Result, error)
		if hp, ok := provider.(HTMLProvider); ok && hp.SupportsTaggedHTML() {
			translateTagged = func(ctx context.Context, tagged Request) (Result, error) {
				return translateWithRetry(ctx, provider, tagged, hp.TranslateTaggedHTML)
			}
		}
		return TranslateHTMLWithTagged(ctx, provider.ID(), request, func(ctx context.Context, plain Request) (Result, error) {
			return translateWithRetry(ctx, provider, plain, provider.Translate)
		}, translateTagged)
	}
	return translateWithRetry(ctx, provider, request, provider.Translate)
}

func translateWithRetry(ctx context.Context, provider Provider, request Request, fn func(context.Context, Request) (Result, error)) (Result, error) {
	if availability := provider.Availability(ctx, request.Languages); availability.Status != Available {
		return Result{}, availability.ErrorFor(provider.ID())
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	result, err := fn(ctx, request)
	if delay, retry := retryDelay(err); retry {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > delay {
			timer := time.NewTimer(delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return Result{}, ctx.Err()
			case <-timer.C:
			}
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			result, err = fn(ctx, request)
		}
	}
	if err != nil {
		return Result{}, err
	}
	if err := result.ValidateAgainst(request); err != nil {
		return Result{}, &Error{Kind: ErrorResponse, ProviderID: provider.ID(), Err: err}
	}
	return result, nil
}

func retryDelay(err error) (time.Duration, bool) {
	var failure *Error
	if !errors.As(err, &failure) {
		return 0, false
	}
	switch failure.Kind {
	case ErrorTemporary:
		return max(temporaryRetryDelay, failure.RetryAfter), true
	case ErrorRateLimited:
		return failure.RetryAfter, failure.RetryAfter > 0
	default:
		return 0, false
	}
}

// ErrorFor returns nil when available and a classified provider error otherwise.
func (availability Availability) ErrorFor(providerID string) error {
	if availability.Status == Available {
		return nil
	}
	kind := ErrorUnavailable
	switch availability.Status {
	case CredentialsRequired:
		kind = ErrorCredentials
	case ServiceRequired:
		kind = ErrorServiceRequired
	case ModelRequired:
		kind = ErrorModelRequired
	case UnsupportedLanguagePair:
		kind = ErrorUnsupportedLanguage
	}
	return &Error{Kind: kind, ProviderID: providerID, Language: availability.Language, Err: availability.Err}
}

func cloneResult(result Result) Result {
	result.Segments = slices.Clone(result.Segments)
	return result
}
