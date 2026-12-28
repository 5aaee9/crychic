// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tinyasr

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"runtime"
	"strings"
)

const (
	// SessionEventCommit appends finalized timed words to the transcript.
	SessionEventCommit = "commit"
	// SessionEventReplace replaces all committed words at Finish when TinyPar
	// inserts full-context paragraph breaks.
	SessionEventReplace = "replace"
	// SessionEventPartial replaces the unstable streaming tail words.
	SessionEventPartial = "partial"
	// SessionEventEOU reports end-of-turn probability at a detected pause.
	SessionEventEOU = "eou"
)

// SessionEvent is one JSON event emitted by tinyasr_session_push or
// tinyasr_session_finish.
type SessionEvent struct {
	Type  string  `json:"type"`
	Words []Word  `json:"words,omitempty"`
	Open  []Word  `json:"open,omitempty"`
	Tail  []Word  `json:"tail,omitempty"`
	At    float64 `json:"at,omitempty"`
	Prob  float64 `json:"p,omitempty"`
}

// ChunkMS returns the model's streaming chunk size in milliseconds, or 0 if
// the model is nil or closed.
func (m *Model) ChunkMS() uint32 {
	if m == nil {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.handle == 0 {
		return 0
	}
	return fnTinyasrChunkMS(m.handle)
}

// Session runs streaming live speech recognition on one language.
// Not safe for concurrent calls on the same instance.
type Session struct {
	handle uintptr
}

// NewSession starts a live streaming transcription session for exactly one
// language code. beam == 0 uses the library default (4); beam == 1 uses greedy
// decoding. lowCPU enables the library's lower-CPU streaming mode.
func (m *Model) NewSession(lang string, beam uint32, lowCPU bool) (*Session, error) {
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
	var lowCPUFlag int32
	if lowCPU {
		lowCPUFlag = 1
	}
	sh := fnTinyasrSessionNew(h, langPtr, 0, beam, lowCPUFlag, &errBuf[0], uintptr(len(errBuf)))
	runtime.KeepAlive(langBytes)
	if sh == 0 {
		msg := errBufString(errBuf)
		if msg == "" {
			msg = "unknown session error"
		}
		return nil, fmt.Errorf("tinyasr: new live session (%s): %s", lang, msg)
	}
	return &Session{handle: sh}, nil
}

// SetContext supplies optional context biasing strings (e.g. room title/topic).
func (s *Session) SetContext(title, description, caption string, score float32) {
	if s == nil || s.handle == 0 {
		return
	}
	tb, tp := optionalCStringBytes(title)
	db, dp := optionalCStringBytes(description)
	cb, cp := optionalCStringBytes(caption)
	fnTinyasrSessionSetContext(s.handle, tp, dp, cp, score)
	runtime.KeepAlive(tb)
	runtime.KeepAlive(db)
	runtime.KeepAlive(cb)
}

// Push feeds a chunk of 16 kHz mono float32 PCM samples in [-1, 1] and returns
// any resulting live transcription events.
func (s *Session) Push(pcm []float32) ([]SessionEvent, error) {
	if s == nil || s.handle == 0 || len(pcm) == 0 {
		return nil, nil
	}
	p := fnTinyasrSessionPush(s.handle, &pcm[0], uintptr(len(pcm)))
	runtime.KeepAlive(pcm)
	return parseSessionEvents(copyCString(p))
}

// Finish flushes remaining buffered audio and returns the final commit/replace
// events.
func (s *Session) Finish() ([]SessionEvent, error) {
	if s == nil || s.handle == 0 {
		return nil, nil
	}
	p := fnTinyasrSessionFinish(s.handle)
	return parseSessionEvents(copyCString(p))
}

// Language returns the canonical language code the model matched for this session.
func (s *Session) Language() string {
	if s == nil || s.handle == 0 {
		return ""
	}
	return copyCString(fnTinyasrSessionLang(s.handle))
}

// Close frees the native Session handle. Safe to call multiple times.
func (s *Session) Close() {
	if s == nil || s.handle == 0 {
		return
	}
	h := s.handle
	s.handle = 0
	fnTinyasrSessionFree(h)
}

func parseSessionEvents(raw string) ([]SessionEvent, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var events []SessionEvent
	if err := json.Unmarshal([]byte(raw), &events); err != nil {
		return nil, fmt.Errorf("tinyasr: decode session events json: %w", err)
	}
	return events, nil
}

// ApplySessionEvents folds streaming events into committed and partial word
// slices and reports whether either slice changed.
func ApplySessionEvents(committed, partial *[]Word, events []SessionEvent) bool {
	if len(events) == 0 {
		return false
	}
	changed := false
	for _, ev := range events {
		switch ev.Type {
		case SessionEventCommit:
			if len(ev.Words) > 0 {
				*committed = append(*committed, ev.Words...)
				changed = true
			}
			if len(*partial) > 0 {
				*partial = nil
				changed = true
			}
		case SessionEventReplace:
			*committed = append((*committed)[:0], ev.Words...)
			*partial = nil
			changed = true
		case SessionEventPartial:
			next := make([]Word, 0, len(ev.Open)+len(ev.Tail))
			next = append(next, ev.Open...)
			next = append(next, ev.Tail...)
			if !wordsEqual(*partial, next) {
				*partial = next
				changed = true
			}
		}
	}
	return changed
}

// FormatSessionWords joins committed and unstable partial words into readable
// text, preserving Join flags across the committed/partial boundary.
func FormatSessionWords(committed, partial []Word) string {
	if len(partial) == 0 {
		return FormatWords(committed)
	}
	if len(committed) == 0 {
		return FormatWords(partial)
	}
	all := make([]Word, 0, len(committed)+len(partial))
	all = append(all, committed...)
	all = append(all, partial...)
	return FormatWords(all)
}

func wordsEqual(a, b []Word) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
