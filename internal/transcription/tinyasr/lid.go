// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tinyasr

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
)

// LIDModel holds a loaded TinyLID spoken language identification model.
type LIDModel struct {
	mu     sync.Mutex
	handle uintptr
}

// LoadLID loads tinylid.bin (and optionally attaches silero_vad.onnx so
// non-speech audio is skipped before classification).
func LoadLID(lidPath, vadPath string) (*LIDModel, error) {
	if err := Load(); err != nil {
		return nil, err
	}
	if lidPath == "" {
		return nil, errors.New("tinyasr: language ID model path is required")
	}
	data, err := os.ReadFile(lidPath)
	if err != nil {
		return nil, fmt.Errorf("tinyasr: read lid model: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("tinyasr: empty lid model")
	}
	h := fnTinylidLoad(&data[0], uintptr(len(data)))
	runtime.KeepAlive(data)
	if h == 0 {
		return nil, errors.New("tinyasr: invalid lid model")
	}
	m := &LIDModel{handle: h}
	if vadPath != "" {
		vadData, err := os.ReadFile(vadPath)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("tinyasr: read vad model for lid: %w", err)
		}
		if len(vadData) == 0 {
			m.Close()
			return nil, errors.New("tinyasr: empty vad model")
		}
		rc := fnTinylidSetVAD(h, &vadData[0], uintptr(len(vadData)))
		runtime.KeepAlive(vadData)
		if rc != 0 {
			m.Close()
			return nil, errors.New("tinyasr: invalid vad model for lid")
		}
	}
	return m, nil
}

// SetThreads configures how many threads TinyLID parallel inference may use.
func (m *LIDModel) SetThreads(threads int) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return
	}
	if threads < 1 {
		threads = 1
	}
	fnTinylidSetThreads(m.handle, uint32(threads))
}

// Languages returns all language codes known to the loaded TinyLID model.
func (m *LIDModel) Languages() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return nil
	}
	n := fnTinylidNumLanguages(m.handle)
	if n == 0 {
		return nil
	}
	out := make([]string, 0, n)
	for i := range n {
		if code := copyCString(fnTinylidLanguage(m.handle, i)); code != "" {
			out = append(out, code)
		}
	}
	return out
}

// Detect identifies the spoken language of 16 kHz mono float32 PCM samples.
// When candidates is empty, all languages known to TinyLID are considered.
// detected is false when no speech was detected.
func (m *LIDModel) Detect(pcm []float32, candidates []string) (string, float32, bool, error) {
	if m == nil {
		return "", 0, false, errors.New("tinyasr: lid model is nil")
	}
	if len(pcm) == 0 {
		return "", 0, false, nil
	}
	m.mu.Lock()
	h := m.handle
	m.mu.Unlock()
	if h == 0 {
		return "", 0, false, errors.New("tinyasr: lid model closed")
	}
	var candBytes []byte
	var candPtr *byte
	if len(candidates) > 0 {
		candBytes, candPtr = cStringBytes(strings.Join(candidates, ","))
	}
	langBuf := make([]byte, 64)
	var prob float32
	rc := fnTinylidDetect(h, &pcm[0], uintptr(len(pcm)), candPtr, &langBuf[0], uintptr(len(langBuf)), &prob)
	runtime.KeepAlive(pcm)
	runtime.KeepAlive(candBytes)
	switch rc {
	case 1:
		return errBufString(langBuf), prob, true, nil
	case 0:
		return "", 0, false, nil
	default:
		return "", 0, false, errors.New("tinyasr: lid detect failed")
	}
}

// Close frees the native TinyLID handle. Safe to call multiple times.
func (m *LIDModel) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	h := m.handle
	m.handle = 0
	m.mu.Unlock()
	if h != 0 {
		fnTinylidFree(h)
	}
}
