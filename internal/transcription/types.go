// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package transcription provides local voice message speech-to-text using
// TinyASR models, with pinned model management, lazy native runtime lifecycle,
// task coalescing, and optional persistent caching.
package transcription

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"

	"crychic/internal/transcription/tinyasr"
)

// Word is a single timed word or character unit from TinyASR.
type Word = tinyasr.Word

// FormatVersion versions the serialized Result payload stored in cache.
const FormatVersion = "v1"

// MessageRef identifies a Matrix message for task coalescing and cache scoping.
type MessageRef struct {
	RoomID  string
	EventID string
}

// ErrorKind categorizes transcription failures for consistent UI handling.
type ErrorKind string

const (
	ErrorUnavailable         ErrorKind = "unavailable"
	ErrorModelRequired       ErrorKind = "model_required"
	ErrorUnsupportedLanguage ErrorKind = "unsupported_language"
	ErrorInvalidRequest      ErrorKind = "invalid_request"
	ErrorAudioTooLong        ErrorKind = "audio_too_long"
	ErrorNoSpeech            ErrorKind = "no_speech"
	ErrorFailed              ErrorKind = "failed"
)

// Error wraps a structured transcription error. When Kind is ErrorModelRequired,
// PackID and Language identify the missing speech model pack.
type Error struct {
	Kind     ErrorKind
	PackID   string
	Language string
	Err      error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.PackID != "" && e.Err != nil {
		return fmt.Sprintf("transcription: %s (%s): %v", e.Kind, e.PackID, e.Err)
	}
	if e.PackID != "" {
		return fmt.Sprintf("transcription: %s (%s)", e.Kind, e.PackID)
	}
	if e.Err != nil {
		return fmt.Sprintf("transcription: %s: %v", e.Kind, e.Err)
	}
	return fmt.Sprintf("transcription: %s", e.Kind)
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// Request describes a single voice message transcription job.
type Request struct {
	AudioPath          string
	FileKey            string
	Language           string // empty for automatic spoken language detection
	PreferredScript    string // e.g. "zh-Hans" or "zh-Hant" when auto-detect resolves "zh"
	ContextTitle       string
	ContextDescription string
	ContextCaption     string
	Beam               uint32
	OnUpdate           func(Result)
}

// Result is the output of transcribing a voice message.
type Result struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	Detected bool   `json:"detected,omitempty"`
	PackID   string `json:"pack_id,omitempty"`
	Words    []Word `json:"words,omitempty"`
}

// CacheKey identifies a transcription result for a particular audio message and
// model configuration.
type CacheKey struct {
	RoomID          string
	EventID         string
	FileKey         string
	Revision        string
	Language        string // requested language or "" for auto
	PreferredScript string
	Beam            uint32
	FormatVersion   string
}

// StorageKey hashes all fields into a fixed-length hex digest suitable for
// persistent storage without exposing raw message identifiers.
func (k CacheKey) StorageKey() string {
	h := sha256.New()
	writePart := func(s string) {
		var buf [binary.MaxVarintLen64]byte
		n := binary.PutUvarint(buf[:], uint64(len(s)))
		h.Write(buf[:n])
		_, _ = io.WriteString(h, s)
	}
	writePart(k.RoomID)
	writePart(k.EventID)
	writePart(k.FileKey)
	writePart(k.Revision)
	writePart(k.Language)
	writePart(k.PreferredScript)
	var beamBuf [4]byte
	binary.LittleEndian.PutUint32(beamBuf[:], k.Beam)
	h.Write(beamBuf[:])
	writePart(k.FormatVersion)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
}

func cloneResult(r Result) Result {
	if len(r.Words) > 0 {
		words := make([]Word, len(r.Words))
		copy(words, r.Words)
		r.Words = words
	}
	return r
}
