// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

type testRegistry map[string]Provider

func (registry testRegistry) Provider(id string) (Provider, bool) {
	provider, found := registry[id]
	return provider, found
}

type testProvider struct {
	id           string
	availability func(context.Context, LanguagePair) Availability
	translate    func(context.Context, Request) (Result, error)
}

func (provider *testProvider) ID() string { return provider.id }
func (provider *testProvider) Availability(ctx context.Context, languages LanguagePair) Availability {
	if provider.availability != nil {
		return provider.availability(ctx, languages)
	}
	return Availability{Status: Available}
}
func (provider *testProvider) Translate(ctx context.Context, request Request) (Result, error) {
	return provider.translate(ctx, request)
}

var testMessage = MessageRef{RoomID: "!room:example.org", EventID: "$message"}

func helloRequest() Request {
	return Request{Languages: LanguagePair{Target: "fr"}, Segments: []Segment{{Text: "hello"}}, Format: TextPlain}
}

func testResult(request Request, text string) Result {
	return Result{Languages: request.Languages, Segments: []TranslatedSegment{{Text: text}}}
}

func selectedManager(t *testing.T, provider *testProvider) *Manager {
	t.Helper()
	manager := NewManager(testRegistry{provider.ID(): provider})
	if err := manager.SelectProvider(ProviderSelection{ID: provider.ID()}); err != nil {
		t.Fatal(err)
	}
	return manager
}

type translationOutcome struct {
	result Result
	err    error
}

func startTranslation(ctx context.Context, manager *Manager, message MessageRef, request Request) <-chan translationOutcome {
	outcome := make(chan translationOutcome, 1)
	go func() {
		result, err := manager.Translate(ctx, message, request)
		outcome <- translationOutcome{result: result, err: err}
	}()
	return outcome
}

func requireTranslation(t *testing.T, result Result, err error, want string) {
	t.Helper()
	if err != nil || len(result.Segments) != 1 || result.Segments[0].Text != want {
		t.Fatalf("got %+v, %v; want %q", result, err, want)
	}
}

func TestManagerProtectedHTMLStaysLocal(t *testing.T) {
	provider := &testProvider{id: "offline", availability: func(context.Context, LanguagePair) Availability {
		t.Error("protected HTML triggered a provider check")
		return Availability{Status: Unavailable}
	}}
	manager := selectedManager(t, provider)
	request := helloRequest()
	request.Format = TextHTML
	request.Segments[0].Text = `<mx-reply>Quoted text</mx-reply><pre><code>keep()</code></pre><a href="matrix:u/a:example.org">A</a>`
	result, err := manager.Translate(t.Context(), testMessage, request)
	requireTranslation(t, result, err, request.Segments[0].Text)
}

func TestManagerSharesTaskAndCachesResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		provider := &testProvider{id: "provider", translate: func(ctx context.Context, request Request) (Result, error) {
			calls.Add(1)
			select {
			case <-release:
				return testResult(request, "bonjour"), nil
			case <-ctx.Done():
				return Result{}, ctx.Err()
			}
		}}
		manager := selectedManager(t, provider)
		request := helloRequest()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := startTranslation(ctx, manager, testMessage, request)
		synctest.Wait()
		second := startTranslation(t.Context(), manager, testMessage, request)
		synctest.Wait()
		third := startTranslation(t.Context(), manager, testMessage, request)
		synctest.Wait()
		cancel()
		if err := (<-first).err; !errors.Is(err, context.Canceled) {
			t.Fatalf("first caller: %v", err)
		}
		close(release)
		outcome := <-second
		requireTranslation(t, outcome.result, outcome.err, "bonjour")
		outcome.result.Segments[0].Text = "changed by caller"
		outcome = <-third
		requireTranslation(t, outcome.result, outcome.err, "bonjour")
		result, err := manager.Translate(t.Context(), testMessage, request)
		requireTranslation(t, result, err, "bonjour")
		if count := calls.Load(); count != 1 {
			t.Fatalf("got %d provider calls, want 1", count)
		}
	})
}

func TestManagerCancelsTaskWhenLastCallerLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		finished := make(chan error, 1)
		provider := &testProvider{id: "provider", translate: func(ctx context.Context, request Request) (Result, error) {
			<-ctx.Done()
			finished <- ctx.Err()
			return Result{}, ctx.Err()
		}}
		manager := selectedManager(t, provider)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		outcome := startTranslation(ctx, manager, testMessage, helloRequest())
		synctest.Wait()
		cancel()
		if err := (<-outcome).err; !errors.Is(err, context.Canceled) {
			t.Fatalf("caller: %v", err)
		}
		if err := <-finished; !errors.Is(err, context.Canceled) {
			t.Fatalf("provider: %v", err)
		}
	})
}

func TestManagerSupersedesChangedLanguage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
			if calls.Add(1) == 1 {
				<-release
				return testResult(request, "obsolete"), nil
			}
			return testResult(request, string(request.Languages.Target)), nil
		}}
		manager := selectedManager(t, provider)
		original := helloRequest()
		first := startTranslation(t.Context(), manager, testMessage, original)
		synctest.Wait()
		changed := original
		changed.Languages.Target = "de"
		result, err := manager.Translate(t.Context(), testMessage, changed)
		requireTranslation(t, result, err, "de")
		if err := (<-first).err; !errors.Is(err, context.Canceled) {
			t.Fatalf("superseded request: %v", err)
		}
		close(release)
		synctest.Wait()
		result, err = manager.Translate(t.Context(), testMessage, original)
		requireTranslation(t, result, err, "fr")
	})
}

func TestManagerReselectInvalidatesResultsAndInFlightWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		oldProvider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
			if request.Segments[0].Text == "edited" {
				<-release
				return testResult(request, "obsolete"), nil
			}
			return testResult(request, "old"), nil
		}}
		replacement := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
			return testResult(request, "new"), nil
		}}
		registry := testRegistry{oldProvider.ID(): oldProvider}
		manager := NewManager(registry)
		selection := ProviderSelection{ID: "provider", Model: "same-model", PromptVersion: "same-prompt"}
		if err := manager.SelectProvider(selection); err != nil {
			t.Fatal(err)
		}
		request := helloRequest()
		result, err := manager.Translate(t.Context(), testMessage, request)
		requireTranslation(t, result, err, "old")
		edited := helloRequest()
		edited.Segments[0].Text = "edited"
		first := startTranslation(t.Context(), manager, testMessage, edited)
		synctest.Wait()
		registry[selection.ID] = replacement
		if err := manager.SelectProvider(selection); err != nil {
			t.Fatal(err)
		}
		if err := (<-first).err; !errors.Is(err, context.Canceled) {
			t.Fatalf("old provider request: %v", err)
		}
		close(release)
		synctest.Wait()
		result, err = manager.Translate(t.Context(), testMessage, request)
		requireTranslation(t, result, err, "new")
		result, err = manager.Translate(t.Context(), testMessage, edited)
		requireTranslation(t, result, err, "new")
	})
}

func TestManagerDeadlineAndConcurrencyLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		var calls atomic.Int32
		provider := &testProvider{id: "provider", translate: func(ctx context.Context, request Request) (Result, error) {
			calls.Add(1)
			// Keep the slot occupied past the caller's deadline.
			<-release
			return testResult(request, "late"), nil
		}}
		manager := selectedManager(t, provider)
		outcomes := make([]<-chan translationOutcome, maxConcurrentTranslations+1)
		for index := range outcomes {
			message := MessageRef{RoomID: testMessage.RoomID, EventID: strconv.Itoa(index)}
			outcomes[index] = startTranslation(t.Context(), manager, message, helloRequest())
		}
		synctest.Wait()
		if count := calls.Load(); count != maxConcurrentTranslations {
			t.Fatalf("got %d provider calls, want %d", count, maxConcurrentTranslations)
		}
		time.Sleep(defaultTranslationTimeout)
		for _, outcome := range outcomes {
			if err := (<-outcome).err; !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline: %v", err)
			}
		}
		close(release)
		synctest.Wait()
		if count := calls.Load(); count != maxConcurrentTranslations {
			t.Fatalf("expired queued task reached the provider: %d calls", count)
		}
	})
}

func TestManagerRetriesOnlyExplicitTransientFailures(t *testing.T) {
	for _, test := range []struct {
		name    string
		failure *Error
		delay   time.Duration
	}{
		{name: "temporary", failure: &Error{Kind: ErrorTemporary}, delay: temporaryRetryDelay},
		{name: "rate limited with delay", failure: &Error{Kind: ErrorRateLimited, RetryAfter: time.Second}, delay: time.Second},
		{name: "rate limited without delay", failure: &Error{Kind: ErrorRateLimited}},
		{name: "delay exceeds deadline", failure: &Error{Kind: ErrorRateLimited, RetryAfter: defaultTranslationTimeout}},
		{name: "quota", failure: &Error{Kind: ErrorQuota}},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var calls int
				provider := &testProvider{id: "provider", translate: func(_ context.Context, _ Request) (Result, error) {
					calls++
					return Result{}, test.failure
				}}
				manager := selectedManager(t, provider)
				started := time.Now()
				_, err := manager.Translate(t.Context(), testMessage, helloRequest())
				if !errors.Is(err, test.failure) {
					t.Fatalf("got %v, want %v", err, test.failure)
				}
				wantCalls := 1
				if test.delay > 0 {
					wantCalls = 2
				}
				if elapsed := time.Since(started); calls != wantCalls || elapsed != test.delay {
					t.Fatalf("got %d calls in %v, want %d in %v", calls, elapsed, wantCalls, test.delay)
				}
			})
		})
	}
}

func TestManagerCancelsRetryBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		provider := &testProvider{id: "provider", translate: func(_ context.Context, _ Request) (Result, error) {
			calls.Add(1)
			return Result{}, &Error{Kind: ErrorRateLimited, RetryAfter: time.Second}
		}}
		manager := selectedManager(t, provider)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		outcome := startTranslation(ctx, manager, testMessage, helloRequest())
		synctest.Wait()
		cancel()
		if err := (<-outcome).err; !errors.Is(err, context.Canceled) {
			t.Fatalf("request canceled during retry delay: %v", err)
		}
		time.Sleep(time.Second)
		if count := calls.Load(); count != 1 {
			t.Fatalf("canceled request was retried: %d calls", count)
		}
	})
}

func TestManagerReportsProviderAvailabilityAndRechecksOnRetry(t *testing.T) {
	provider := &testProvider{id: "provider", availability: func(context.Context, LanguagePair) Availability {
		return Availability{Status: ModelRequired}
	}}
	manager := selectedManager(t, provider)
	request := helloRequest()
	_, err := manager.Translate(t.Context(), testMessage, request)
	requireErrorKind(t, err, ErrorModelRequired)
	provider.availability = nil
	provider.translate = func(_ context.Context, request Request) (Result, error) {
		return testResult(request, "bonjour"), nil
	}
	result, err := manager.Translate(t.Context(), testMessage, request)
	requireTranslation(t, result, err, "bonjour")
}

func TestManagerCacheSeparatesEditsAndContext(t *testing.T) {
	var calls int
	provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
		calls++
		return testResult(request, request.Segments[0].Text+request.Context), nil
	}}
	manager := selectedManager(t, provider)
	for _, test := range []struct{ text, surrounding, want string }{
		{"hello", "", "hello"},
		{"goodbye", "", "goodbye"},
		{"goodbye", "!", "goodbye!"},
		{"goodbye", "", "goodbye"},
	} {
		request := helloRequest()
		request.Segments[0].Text = test.text
		request.Context = test.surrounding
		result, err := manager.Translate(t.Context(), testMessage, request)
		requireTranslation(t, result, err, test.want)
	}
	if calls != 3 {
		t.Fatalf("got %d provider calls, want 3", calls)
	}
}

func TestManagerDoesNotCacheMalformedResult(t *testing.T) {
	var calls int
	provider := &testProvider{id: "provider", translate: func(_ context.Context, request Request) (Result, error) {
		calls++
		if calls == 1 {
			return Result{Languages: request.Languages}, nil
		}
		return testResult(request, "bonjour"), nil
	}}
	manager := selectedManager(t, provider)
	request := helloRequest()
	_, err := manager.Translate(t.Context(), testMessage, request)
	requireErrorKind(t, err, ErrorResponse)
	result, err := manager.Translate(t.Context(), testMessage, request)
	requireTranslation(t, result, err, "bonjour")
}

func TestManagerTranslateTextBypassesCacheAndCancels(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		provider := &testProvider{id: "provider", translate: func(ctx context.Context, request Request) (Result, error) {
			if n := calls.Add(1); n == 3 {
				<-ctx.Done()
				return Result{}, ctx.Err()
			}
			return testResult(request, "bonjour"), nil
		}}
		manager := selectedManager(t, provider)
		for range 2 {
			result, err := manager.TranslateText(t.Context(), helloRequest())
			requireTranslation(t, result, err, "bonjour")
		}
		if calls.Load() != 2 {
			t.Fatalf("got %d calls, want 2 uncached draft translations", calls.Load())
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := manager.TranslateText(ctx, helloRequest())
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled draft translation = %v, want context.Canceled", err)
		}
	})
}
