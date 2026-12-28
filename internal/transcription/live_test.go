// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package transcription

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/transcription/tinyasr"
	"crychic/internal/voicemsg"
)

type fakeLiveSession struct {
	lang       string
	contextSet string
	pushed     int
	pushCalls  int
	closed     atomic.Bool
}

func (f *fakeLiveSession) SetContext(title, _, _ string, _ float32) { f.contextSet = title }
func (f *fakeLiveSession) Language() string                         { return f.lang }
func (f *fakeLiveSession) Close()                                   { f.closed.Store(true) }

func (f *fakeLiveSession) Push(pcm []float32) ([]tinyasr.SessionEvent, error) {
	f.pushed += len(pcm)
	f.pushCalls++
	if f.pushCalls == 1 {
		return []tinyasr.SessionEvent{{
			Type: tinyasr.SessionEventPartial,
			Open: []tinyasr.Word{{Text: "Hello", Start: 0.1, End: 0.3}},
		}}, nil
	}
	return []tinyasr.SessionEvent{
		{Type: tinyasr.SessionEventCommit, Words: []tinyasr.Word{{Text: "Hello,", Start: 0.1, End: 0.4}}},
		{Type: tinyasr.SessionEventPartial, Tail: []tinyasr.Word{{Text: "world", Start: 0.5, End: 0.7}}},
	}, nil
}

func (f *fakeLiveSession) Finish() ([]tinyasr.SessionEvent, error) {
	if f.pushed == 0 {
		return nil, nil
	}
	return []tinyasr.SessionEvent{{
		Type:  tinyasr.SessionEventReplace,
		Words: []tinyasr.Word{{Text: "Hello,", Start: 0.1, End: 0.4}, {Text: "world!", Start: 0.5, End: 0.9}},
	}}, nil
}

func TestRuntimeStartLiveExplicitLanguage(t *testing.T) {
	t.Parallel()
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	for _, asset := range []AssetSpec{builtinPack(t, cat, "en-es-it-pt").AssetSpec, VADAsset} {
		installFakeAsset(t, cat, asset)
	}

	var sess *fakeLiveSession
	rt := NewRuntime(RuntimeConfig{
		IdleTimeout: time.Minute,
		loadASR: func(string, string) (asrModelBackend, error) {
			return &capturingASRModel{onSession: func(s *fakeLiveSession) { sess = s }}, nil
		},
		onIdleUnload: func() {},
	})
	defer rt.Close()

	var mu sync.Mutex
	var updates []LiveUpdate
	live, err := rt.StartLive(t.Context(), cat, LiveRequest{
		Language:     "en",
		ContextTitle: "Team Chat",
		OnUpdate: func(u LiveUpdate) {
			mu.Lock()
			updates = append(updates, u)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartLive: %v", err)
	}
	if err := live.Push(make([]float32, 4000)); err != nil {
		t.Fatalf("Push 1: %v", err)
	}
	if err := live.Push(make([]float32, 4000)); err != nil {
		t.Fatalf("Push 2: %v", err)
	}
	res, err := live.Finish(t.Context())
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	if res.Text != "Hello, world!" || res.Language != "en" || res.Detected || res.PackID != "en-es-it-pt" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if sess == nil || sess.contextSet != "Team Chat" || !sess.closed.Load() {
		t.Fatalf("session state = %+v, want context set and closed", sess)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updates) == 0 || !updates[len(updates)-1].Final || updates[len(updates)-1].Text != "Hello, world!" {
		t.Fatalf("unexpected updates: %+v", updates)
	}
}

type capturingASRModel struct {
	fakeASRModel
	onSession func(*fakeLiveSession)
}

func (m *capturingASRModel) NewSession(lang string, _ uint32, _ bool) (asrSessionBackend, error) {
	s := &fakeLiveSession{lang: lang}
	if m.onSession != nil {
		m.onSession(s)
	}
	return s, nil
}

func TestRuntimeStartLiveAutoDetectShortAndStreaming(t *testing.T) {
	t.Parallel()
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	for _, asset := range []AssetSpec{builtinPack(t, cat, "en-es-it-pt").AssetSpec, VADAsset, LIDAsset} {
		installFakeAsset(t, cat, asset)
	}

	rt := NewRuntime(RuntimeConfig{
		IdleTimeout: time.Minute,
		loadASR: func(string, string) (asrModelBackend, error) {
			return &fakeASRModel{}, nil
		},
		loadLID: func(string, string) (lidModelBackend, error) {
			return &fakeLIDModel{lang: "en"}, nil
		},
		onIdleUnload: func() {},
	})
	defer rt.Close()

	// Short utterance (< 2s) finishes cleanly via final LID probe.
	shortLive, err := rt.StartLive(t.Context(), cat, LiveRequest{})
	if err != nil {
		t.Fatalf("StartLive short: %v", err)
	}
	if err := shortLive.Push(make([]float32, voicemsg.TranscriptionSampleRate)); err != nil {
		t.Fatalf("Push short: %v", err)
	}
	res, err := shortLive.Finish(t.Context())
	if err != nil {
		t.Fatalf("Finish short: %v", err)
	}
	if res.Text != "Hello, world!" || !res.Detected || res.Language != "en" {
		t.Fatalf("short result = %+v", res)
	}

	// Longer utterance (>= 2s) triggers streaming LID before Finish.
	liveDetected := make(chan LiveUpdate, 8)
	longLive, err := rt.StartLive(t.Context(), cat, LiveRequest{
		OnUpdate: func(u LiveUpdate) { liveDetected <- u },
	})
	if err != nil {
		t.Fatalf("StartLive long: %v", err)
	}
	if err := longLive.Push(make([]float32, liveLIDMinSamples)); err != nil {
		t.Fatalf("Push long: %v", err)
	}
	select {
	case u := <-liveDetected:
		if u.Text == "" || !u.Detected || u.Final {
			t.Fatalf("unexpected streaming update: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for streaming update after auto-detect")
	}
	longLive.Close()
}

func TestRuntimeStartLiveModelRequiredAndNoSpeech(t *testing.T) {
	t.Parallel()
	cat := NewCatalog(CatalogConfig{Root: t.TempDir()})
	rt := NewRuntime(RuntimeConfig{IdleTimeout: time.Minute, onIdleUnload: func() {}})
	defer rt.Close()

	_, err := rt.StartLive(t.Context(), cat, LiveRequest{Language: "zh-Hans"})
	var trErr *Error
	if !errors.As(err, &trErr) || trErr.Kind != ErrorModelRequired || trErr.PackID != "zh" {
		t.Fatalf("StartLive missing model = %v, want ErrorModelRequired(zh)", err)
	}

	// Empty recording returns ErrorNoSpeech on Finish.
	for _, asset := range []AssetSpec{builtinPack(t, cat, "en-es-it-pt").AssetSpec, VADAsset, LIDAsset} {
		installFakeAsset(t, cat, asset)
	}
	rt2 := NewRuntime(RuntimeConfig{
		IdleTimeout:  time.Minute,
		loadASR:      func(string, string) (asrModelBackend, error) { return &fakeASRModel{}, nil },
		loadLID:      func(string, string) (lidModelBackend, error) { return &fakeLIDModel{lang: ""}, nil },
		onIdleUnload: func() {},
	})
	defer rt2.Close()

	live, err := rt2.StartLive(t.Context(), cat, LiveRequest{})
	if err != nil {
		t.Fatalf("StartLive: %v", err)
	}
	if err := live.Push(make([]float32, 4000)); err != nil {
		t.Fatalf("Push: %v", err)
	}
	_, err = live.Finish(t.Context())
	if !errors.As(err, &trErr) || trErr.Kind != ErrorNoSpeech {
		t.Fatalf("Finish silence = %v, want ErrorNoSpeech", err)
	}
}
