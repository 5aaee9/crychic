// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/config"
	"crychic/internal/translation"
)

func TestAppleHelperProcess(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_APPLE_HELPER") != "1" {
		return
	}
	stateFile := os.Getenv("CRYCHIC_TEST_APPLE_STATE")
	appendState := func(entry string) {
		if stateFile == "" {
			return
		}
		f, err := os.OpenFile(stateFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		_, _ = f.WriteString(entry + "\n")
		_ = f.Close()
	}
	countStarts := func() int {
		if stateFile == "" {
			return 0
		}
		data, err := os.ReadFile(stateFile)
		if err != nil {
			return 0
		}
		count := 0
		for _, line := range strings.Split(string(data), "\n") {
			if line == "start" {
				count++
			}
		}
		return count
	}

	appendState("start")
	starts := countStarts()

	var writeMu sync.Mutex
	writeResp := func(resp appleResponse) {
		data, err := json.Marshal(resp)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = os.Stdout.Write(append(data, '\n'))
		writeMu.Unlock()
	}

	var cancelMu sync.Mutex
	cancels := make(map[uint64]context.CancelFunc)

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 64*1024), maxResponseBytes)
	for scanner.Scan() {
		var req appleRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			os.Exit(3)
		}
		switch req.Op {
		case appleOpCancel:
			appendState("cancel")
			cancelMu.Lock()
			if stop := cancels[req.ID]; stop != nil {
				stop()
				delete(cancels, req.ID)
			}
			cancelMu.Unlock()
		case appleOpAvailability:
			switch {
			case req.Target == "sv":
				writeResp(appleResponse{ID: req.ID, Status: "unsupported"})
			case req.Source == "ja" || req.Target == "ja":
				writeResp(appleResponse{ID: req.ID, Status: "supported"})
			default:
				writeResp(appleResponse{ID: req.ID, Status: "installed"})
			}
		case appleOpPrepare:
			if req.Target == "ko" {
				writeResp(appleResponse{
					ID:    req.ID,
					Error: &appleError{Code: "user_cancelled", Message: "cancelled by user"},
				})
				continue
			}
			writeResp(appleResponse{ID: req.ID, Status: "installed"})
		case appleOpTranslate:
			if req.Source == "ja" || req.Target == "ja" {
				writeResp(appleResponse{
					ID:    req.ID,
					Error: &appleError{Code: "model_required", Message: "model not installed"},
				})
				continue
			}
			if len(req.Texts) > 0 && strings.Contains(req.Texts[0], "__crash_once__") && starts == 1 {
				os.Exit(2)
			}
			if len(req.Texts) > 0 && strings.Contains(req.Texts[0], "__corrupt__") {
				writeMu.Lock()
				_, _ = os.Stdout.WriteString("not-valid-json\n")
				writeMu.Unlock()
				continue
			}
			if len(req.Texts) > 0 && strings.Contains(req.Texts[0], "__slow__") {
				reqCtx, stop := context.WithCancel(context.Background())
				cancelMu.Lock()
				cancels[req.ID] = stop
				cancelMu.Unlock()
				go func(id uint64, target string, texts []string) {
					defer func() {
						cancelMu.Lock()
						delete(cancels, id)
						cancelMu.Unlock()
						stop()
					}()
					select {
					case <-reqCtx.Done():
					case <-time.After(5 * time.Second):
						writeResp(appleResponse{ID: id, SourceDetected: "en", Texts: texts})
					}
				}(req.ID, req.Target, req.Texts)
				continue
			}
			src := req.Source
			detected := src
			if detected == "" {
				detected = "en"
			}
			out := make([]string, len(req.Texts))
			for i, text := range req.Texts {
				out[i] = fmt.Sprintf("[%s->%s]%s", detected, req.Target, text)
			}
			writeResp(appleResponse{ID: req.ID, SourceDetected: detected, Texts: out})
		}
	}
	appendState("exit")
	os.Exit(0)
}

func newFakeAppleProvider(t *testing.T, idleTimeout time.Duration) (*appleProvider, string) {
	t.Helper()
	stateFile := filepath.Join(t.TempDir(), "state.log")
	provider := newAppleTranslate(AppleTranslateID, appleTranslateConfig{
		helperPath:  os.Args[0],
		helperArgs:  []string{"-test.run=^TestAppleHelperProcess$"},
		helperEnv:   []string{"CRYCHIC_TEST_APPLE_HELPER=1", "CRYCHIC_TEST_APPLE_STATE=" + stateFile},
		idleTimeout: idleTimeout,
	})
	t.Cleanup(func() { _ = provider.Close() })
	return provider, stateFile
}

func readStateLines(stateFile string) []string {
	data, err := os.ReadFile(stateFile)
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func countState(stateFile, target string) int {
	count := 0
	for _, line := range readStateLines(stateFile) {
		if line == target {
			count++
		}
	}
	return count
}

func waitForStateCount(t *testing.T, stateFile, target string, want int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if countState(stateFile, target) >= want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d %q events; got %v", want, target, readStateLines(stateFile))
}

func TestAppleLanguageMappingAndPairs(t *testing.T) {
	validCases := []struct {
		pair       translation.LanguagePair
		wantSource string
		wantTarget string
	}{
		{translation.LanguagePair{Source: "", Target: "zh-TW"}, "", "zh-Hant"},
		{translation.LanguagePair{Source: "", Target: "zh-HK"}, "", "zh-Hant"},
		{translation.LanguagePair{Source: "", Target: "zh-CN"}, "", "zh-Hans"},
		{translation.LanguagePair{Source: "en-GB", Target: "zh-Hant"}, "en-GB", "zh-Hant"},
		{translation.LanguagePair{Source: "en", Target: "zh"}, "en", "zh-Hans"},
		{translation.LanguagePair{Source: "fr-FR", Target: "pt-BR"}, "fr", "pt-BR"},
	}
	for _, tc := range validCases {
		src, dst, err := appleLanguagePair(tc.pair, AppleTranslateID)
		if err != nil {
			t.Fatalf("pair %+v unexpected error: %v", tc.pair, err)
		}
		if src != tc.wantSource || dst != tc.wantTarget {
			t.Fatalf("pair %+v = (%q, %q), want (%q, %q)", tc.pair, src, dst, tc.wantSource, tc.wantTarget)
		}
	}

	invalidPairs := []translation.LanguagePair{
		{Source: "", Target: ""},
		{Source: "not-a-lang-!!!", Target: "en"},
		{Source: "en", Target: "en"},
		{Source: "en-US", Target: "en-GB"},
		{Source: "zh-Hans", Target: "zh-Hant"},
		{Source: "zh-TW", Target: "zh-CN"},
	}
	for _, pair := range invalidPairs {
		if _, _, err := appleLanguagePair(pair, AppleTranslateID); err == nil {
			t.Fatalf("pair %+v should fail", pair)
		} else {
			requireError(t, err, translation.ErrorUnsupportedLanguage)
		}
	}

	majorCases := map[string]int{
		"15.0":     15,
		"15.5.1":   15,
		"26.1\x00": 26,
		"14.7":     14,
		"":         0,
		"invalid":  0,
		"-1.0":     0,
	}
	for input, want := range majorCases {
		if got := parseMacOSMajor(input); got != want {
			t.Fatalf("parseMacOSMajor(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestAppleTranslatePlainBatchAndHTML(t *testing.T) {
	provider, _ := newFakeAppleProvider(t, time.Minute)

	req := translation.Request{
		Languages: translation.LanguagePair{Target: "zh-TW"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}, {Text: "World"}},
	}
	res, err := provider.Translate(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := res.ValidateAgainst(req); err != nil {
		t.Fatal(err)
	}
	if res.Languages.Source != "en" || res.Segments[0].Text != "[en->zh-Hant]Hello" || res.Segments[1].Text != "[en->zh-Hant]World" {
		t.Fatalf("unexpected plain result: %+v", res)
	}

	htmlReq := translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextHTML,
		Segments:  []translation.Segment{{Text: "<p>Hello <code>x</code> world</p>"}},
	}
	htmlRes, err := provider.Translate(t.Context(), htmlReq)
	if err != nil {
		t.Fatal(err)
	}
	if htmlRes.Segments[0].Text != "<p>[en-&gt;fr]Hello <code>x</code> [en-&gt;fr]world</p>" {
		t.Fatalf("unexpected HTML result: %q", htmlRes.Segments[0].Text)
	}

	ctxReq := req
	ctxReq.Context = "surrounding"
	_, err = provider.Translate(t.Context(), ctxReq)
	requireError(t, err, translation.ErrorInvalidRequest)
}

func TestAppleAvailabilityAndPrepareLanguage(t *testing.T) {
	provider, _ := newFakeAppleProvider(t, time.Minute)

	if avail := provider.Availability(t.Context(), translation.LanguagePair{Target: "zh-Hans"}); avail.Status != translation.Available {
		t.Fatalf("installed availability = %+v", avail)
	}
	if avail := provider.Availability(t.Context(), translation.LanguagePair{Target: "ja"}); avail.Status != translation.ModelRequired {
		t.Fatalf("supported availability = %+v", avail)
	}
	if avail := provider.Availability(t.Context(), translation.LanguagePair{Target: "sv"}); avail.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("unsupported availability = %+v", avail)
	}

	// Translating with an uninstalled model fails with ModelRequired and never downloads.
	_, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Target: "ja"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	requireError(t, err, translation.ErrorModelRequired)

	// Explicit preparation succeeds for downloadable pairs and reports cancellation as ModelRequired.
	if err := provider.PrepareLanguage(t.Context(), translation.LanguagePair{Source: "en", Target: "ja"}); err != nil {
		t.Fatalf("PrepareLanguage unexpected error: %v", err)
	}
	err = provider.PrepareLanguage(t.Context(), translation.LanguagePair{Source: "en", Target: "ko"})
	requireError(t, err, translation.ErrorModelRequired)
}

func TestAppleCancelDoesNotKillWarmHelper(t *testing.T) {
	provider, stateFile := newFakeAppleProvider(t, time.Minute)

	slowCtx, cancel := context.WithCancel(t.Context())
	errCh := make(chan error, 1)
	go func() {
		_, err := provider.Translate(slowCtx, translation.Request{
			Languages: translation.LanguagePair{Source: "en", Target: "fr"},
			Format:    translation.TextPlain,
			Segments:  []translation.Segment{{Text: "__slow__"}},
		})
		errCh <- err
	}()

	waitForStateCount(t, stateFile, "start", 1, 2*time.Second)

	// Concurrent request succeeds while slow request is in flight.
	fastRes, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Quick"}},
	})
	if err != nil || fastRes.Segments[0].Text != "[en->fr]Quick" {
		t.Fatalf("concurrent request failed: %+v, %v", fastRes, err)
	}

	cancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request got %v, want context.Canceled", err)
	}
	waitForStateCount(t, stateFile, "cancel", 1, 2*time.Second)

	// Helper stayed warm and was not restarted.
	afterRes, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "After"}},
	})
	if err != nil || afterRes.Segments[0].Text != "[en->fr]After" {
		t.Fatalf("post-cancel request failed: %+v, %v", afterRes, err)
	}
	if starts := countState(stateFile, "start"); starts != 1 {
		t.Fatalf("helper restarted %d times, want 1", starts)
	}
}

func TestAppleCrashAndCorruptStreamRecovery(t *testing.T) {
	provider, stateFile := newFakeAppleProvider(t, time.Minute)
	reg := &Registry{providers: map[string]translation.Provider{AppleTranslateID: provider}}
	manager := translation.NewManager(reg)
	defer manager.Close()
	if err := manager.SelectProvider(translation.ProviderSelection{ID: AppleTranslateID}); err != nil {
		t.Fatal(err)
	}

	// First attempt crashes helper; Manager retries once on ErrorTemporary and succeeds.
	res, err := manager.TranslateText(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "__crash_once__"}},
	})
	if err != nil || res.Segments[0].Text != "[en->fr]__crash_once__" {
		t.Fatalf("crash recovery failed: %+v, %v", res, err)
	}
	if starts := countState(stateFile, "start"); starts != 2 {
		t.Fatalf("expected 2 helper starts after crash recovery, got %d", starts)
	}

	// Corrupted stdout discards the helper and next request respawns cleanly.
	_, err = provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "__corrupt__"}},
	})
	requireError(t, err, translation.ErrorTemporary)

	okRes, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Recovered"}},
	})
	if err != nil || okRes.Segments[0].Text != "[en->fr]Recovered" {
		t.Fatalf("post-corrupt recovery failed: %+v, %v", okRes, err)
	}
	if starts := countState(stateFile, "start"); starts != 3 {
		t.Fatalf("expected 3 helper starts, got %d", starts)
	}
}

func TestAppleIdleTimeoutAndClose(t *testing.T) {
	provider, stateFile := newFakeAppleProvider(t, 60*time.Millisecond)

	if _, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "First"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitForStateCount(t, stateFile, "exit", 1, 2*time.Second)

	if _, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Second"}},
	}); err != nil {
		t.Fatal(err)
	}
	waitForStateCount(t, stateFile, "start", 2, 2*time.Second)

	if err := provider.Close(); err != nil {
		t.Fatal(err)
	}
	waitForStateCount(t, stateFile, "exit", 2, 2*time.Second)

	_, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Closed"}},
	})
	requireError(t, err, translation.ErrorUnavailable)
}

func TestAppleUnavailableAndServiceCloser(t *testing.T) {
	provider := newAppleTranslate(AppleTranslateID, appleTranslateConfig{
		unavailableErr: errors.New("requires macOS 15"),
	})
	if avail := provider.Availability(t.Context(), translation.LanguagePair{Target: "fr"}); avail.Status != translation.Unavailable {
		t.Fatalf("unavailable status = %+v", avail)
	}
	_, err := provider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	requireError(t, err, translation.ErrorUnavailable)

	if runtime.GOOS != "darwin" {
		if AppleTranslateAvailable() {
			t.Fatal("AppleTranslateAvailable should be false on non-darwin")
		}
		_, err := NewConfigured(config.TranslationProviderPrefs{ID: AppleTranslateID, Kind: AppleTranslateID, Enabled: true}, nil, nil, nil)
		requireError(t, err, translation.ErrorUnavailable)
	}

	var closed atomic.Bool
	svc := &Service{
		managers: map[string]*translation.Manager{},
		closers:  []io.Closer{closerFunc(func() error { closed.Store(true); return nil })},
	}
	svc.Close()
	if !closed.Load() {
		t.Fatal("Service.Close did not close registered provider closers")
	}
}

type closerFunc func() error

func (fn closerFunc) Close() error { return fn() }
