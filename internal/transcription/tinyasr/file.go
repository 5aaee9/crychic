// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tinyasr

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
)

// Word is a single timed unit returned by TinyASR file transcription.
type Word struct {
	Text  string  `json:"text"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Join  bool    `json:"join,omitempty"`
}

// Model holds a loaded TinyASR model bundle (.tzf + silero_vad.onnx + optional .tpar).
type Model struct {
	mu     sync.Mutex
	handle uintptr
}

// LoadModel loads an uncompressed .tzf model and silero_vad.onnx directly from
// disk paths using tinyasr_load_file (streaming one tensor at a time).
func LoadModel(asrPath, vadPath string) (*Model, error) {
	if err := Load(); err != nil {
		return nil, err
	}
	if asrPath == "" || vadPath == "" {
		return nil, errors.New("tinyasr: model and VAD paths are required")
	}
	asrBytes, asrPtr := cStringBytes(asrPath)
	vadBytes, vadPtr := cStringBytes(vadPath)
	errBuf := make([]byte, errBufSize)
	h := fnTinyasrLoadFile(asrPtr, vadPtr, &errBuf[0], uintptr(len(errBuf)))
	runtime.KeepAlive(asrBytes)
	runtime.KeepAlive(vadBytes)
	if h == 0 {
		msg := errBufString(errBuf)
		if msg == "" {
			msg = "unknown load error"
		}
		return nil, fmt.Errorf("tinyasr: load model: %s", msg)
	}
	return &Model{handle: h}, nil
}

// SetThreads configures how many worker threads the model's parallel passes use.
func (m *Model) SetThreads(threads int) {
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
	fnTinyasrSetThreads(m.handle, uint32(threads))
}

// SetParagraphModel attaches an optional uncompressed .tpar model for paragraph
// and line-break formatting. Passing an empty path disables paragraphing.
func (m *Model) SetParagraphModel(paraPath string) error {
	if m == nil {
		return errors.New("tinyasr: model is nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return errors.New("tinyasr: model closed")
	}
	paraBytes, paraPtr := optionalCStringBytes(paraPath)
	errBuf := make([]byte, errBufSize)
	ok := fnTinyasrSetParaFile(m.handle, paraPtr, &errBuf[0], uintptr(len(errBuf)))
	runtime.KeepAlive(paraBytes)
	if ok == 0 {
		msg := errBufString(errBuf)
		if msg == "" {
			msg = "unknown paragraph model error"
		}
		return fmt.Errorf("tinyasr: set paragraph model: %s", msg)
	}
	return nil
}

// Languages returns the language codes declared by the loaded .tzf model.
func (m *Model) Languages() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return nil
	}
	n := fnTinyasrLangCount(m.handle)
	if n == 0 {
		return nil
	}
	out := make([]string, 0, n)
	for i := range n {
		if code := copyCString(fnTinyasrLang(m.handle, i)); code != "" {
			out = append(out, code)
		}
	}
	return out
}

// Close releases the native model handle. Safe to call multiple times.
func (m *Model) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	h := m.handle
	m.handle = 0
	m.mu.Unlock()
	if h != 0 {
		fnTinyasrFree(h)
	}
}

// FileTranscriber runs chunked full-context file transcription on one language.
// Not safe for concurrent calls on the same instance.
type FileTranscriber struct {
	handle uintptr
}

// NewFile starts a file transcription session for exactly one language code.
// beam == 0 uses the library default (4); beam == 1 uses greedy decoding.
func (m *Model) NewFile(lang string, beam uint32) (*FileTranscriber, error) {
	if m == nil {
		return nil, errors.New("tinyasr: model is nil")
	}
	if lang == "" {
		return nil, errors.New("tinyasr: language code is required")
	}
	m.mu.Lock()
	h := m.handle
	m.mu.Unlock()
	if h == 0 {
		return nil, errors.New("tinyasr: model closed")
	}
	langBytes, langPtr := cStringBytes(lang)
	errBuf := make([]byte, errBufSize)
	fh := fnTinyasrFileNew(h, langPtr, beam, &errBuf[0], uintptr(len(errBuf)))
	runtime.KeepAlive(langBytes)
	if fh == 0 {
		msg := errBufString(errBuf)
		if msg == "" {
			msg = "unknown session error"
		}
		return nil, fmt.Errorf("tinyasr: new file transcriber (%s): %s", lang, msg)
	}
	return &FileTranscriber{handle: fh}, nil
}

// SetContext supplies optional context biasing strings (e.g. room title/topic).
func (f *FileTranscriber) SetContext(title, description, caption string, score float32) {
	if f == nil || f.handle == 0 {
		return
	}
	tb, tp := optionalCStringBytes(title)
	db, dp := optionalCStringBytes(description)
	cb, cp := optionalCStringBytes(caption)
	fnTinyasrFileSetContext(f.handle, tp, dp, cp, score)
	runtime.KeepAlive(tb)
	runtime.KeepAlive(db)
	runtime.KeepAlive(cb)
}

// Push feeds a chunk of 16 kHz mono float32 PCM samples in [-1, 1].
func (f *FileTranscriber) Push(pcm []float32) {
	if f == nil || f.handle == 0 || len(pcm) == 0 {
		return
	}
	fnTinyasrFilePush(f.handle, &pcm[0], uintptr(len(pcm)))
	runtime.KeepAlive(pcm)
}

// Finish marks end-of-audio so remaining buffered audio can be drained via Next.
func (f *FileTranscriber) Finish() {
	if f == nil || f.handle == 0 {
		return
	}
	fnTinyasrFileFinish(f.handle)
}

// Language returns the canonical language code the model matched for this file.
func (f *FileTranscriber) Language() string {
	if f == nil || f.handle == 0 {
		return ""
	}
	return copyCString(fnTinyasrFileLang(f.handle))
}

// Next returns the next completed segment of timed words, or (nil, false, nil)
// when more audio is needed or all segments have been drained.
func (f *FileTranscriber) Next() ([]Word, bool, error) {
	if f == nil || f.handle == 0 {
		return nil, false, nil
	}
	p := fnTinyasrFileNext(f.handle)
	if p == nil {
		return nil, false, nil
	}
	raw := copyCString(p)
	if raw == "" {
		return nil, true, nil
	}
	var words []Word
	if err := json.Unmarshal([]byte(raw), &words); err != nil {
		return nil, false, fmt.Errorf("tinyasr: decode words json: %w", err)
	}
	return words, true, nil
}

// Progress returns the fraction [0, 1] of pushed audio decoded so far.
func (f *FileTranscriber) Progress() float32 {
	if f == nil || f.handle == 0 {
		return 0
	}
	return fnTinyasrFileProgress(f.handle)
}

// Position returns the decoded audio position in seconds.
func (f *FileTranscriber) Position() float32 {
	if f == nil || f.handle == 0 {
		return 0
	}
	return fnTinyasrFilePosition(f.handle)
}

// Close frees the native FileTranscriber handle. Safe to call multiple times.
func (f *FileTranscriber) Close() {
	if f == nil || f.handle == 0 {
		return
	}
	h := f.handle
	f.handle = 0
	fnTinyasrFileFree(h)
}

// FormatWords joins TinyASR timed words into readable text, respecting join
// flags and paragraph newline markers inserted by TinyPar.
func FormatWords(words []Word) string {
	var b strings.Builder
	needSpace := false
	for _, w := range words {
		if w.Text == "" {
			continue
		}
		if w.Text == "\n" || w.Text == "\n\n" {
			b.WriteString(w.Text)
			needSpace = false
			continue
		}
		if needSpace && !w.Join {
			b.WriteByte(' ')
		}
		b.WriteString(w.Text)
		needSpace = !strings.HasSuffix(w.Text, "\n")
	}
	return strings.TrimSpace(b.String())
}
