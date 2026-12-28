// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"strings"
	"time"
)

// DefaultTranscriptionCacheRetention is how long persisted voice transcripts
// are kept when disk caching is enabled and CacheRetentionSeconds is 0.
const DefaultTranscriptionCacheRetention = 7 * 24 * time.Hour

// TranscriptionPrefs configures local on-device voice message transcription.
type TranscriptionPrefs struct {
	Enabled               bool   `json:"enabled,omitzero"`
	Language              string `json:"language,omitempty"`
	AttachOnSend          bool   `json:"attach_on_send,omitzero"`
	CacheEnabled          bool   `json:"cache_enabled,omitzero"`
	CacheRetentionSeconds int    `json:"cache_retention_seconds,omitzero"`
}

// CacheRetention returns the configured persistent cache retention period.
func (p TranscriptionPrefs) CacheRetention() time.Duration {
	if p.CacheRetentionSeconds <= 0 {
		return DefaultTranscriptionCacheRetention
	}
	return time.Duration(p.CacheRetentionSeconds) * time.Second
}

// Normalize trims and canonicalizes transcription preferences.
func (p TranscriptionPrefs) Normalize() TranscriptionPrefs {
	p.Language = strings.TrimSpace(p.Language)
	if p.CacheRetentionSeconds < 0 {
		p.CacheRetentionSeconds = 0
	}
	return p
}
