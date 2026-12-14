// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"fmt"
	"net/url"
	"strings"
)

// TranslationDisplayMode chooses how translated messages appear in the timeline.
type TranslationDisplayMode string

const (
	// TranslationDisplayReplace replaces the message body in place while preserving rich text.
	TranslationDisplayReplace TranslationDisplayMode = ""
	// TranslationDisplayBilingual shows the translation below the original message.
	TranslationDisplayBilingual TranslationDisplayMode = "bilingual"
)

type TranslationPrefs struct {
	Enabled         bool                   `json:"enabled,omitempty"`
	DisplayMode     TranslationDisplayMode `json:"display_mode,omitempty"`
	DefaultProvider string                 `json:"default_provider,omitempty"`
	// TargetLanguage is a BCP 47 tag, or empty to follow the interface language.
	TargetLanguage string                     `json:"target_language,omitempty"`
	Providers      []TranslationProviderPrefs `json:"providers,omitempty"`
	CacheEnabled   bool                       `json:"cache_enabled"`
	// CacheRetentionSeconds is zero to use the built-in retention period.
	CacheRetentionSeconds int `json:"cache_retention_seconds,omitempty"`
	// Rooms holds per-room language overrides and auto-translation preferences keyed by room ID.
	Rooms map[string]RoomTranslationPrefs `json:"rooms,omitempty"`
}

type RoomTranslationPrefs struct {
	// SourceLanguage is a BCP 47 tag, or empty for auto-detection.
	SourceLanguage string `json:"source_language,omitempty"`
	// TargetLanguage is a BCP 47 tag, or empty to follow the global target language.
	TargetLanguage string `json:"target_language,omitempty"`
	// SendTargetLanguage is a BCP 47 tag for outgoing draft translation in this room.
	SendTargetLanguage string `json:"send_target_language,omitempty"`
	// AutoTranslate automatically translates visible messages in this room.
	AutoTranslate bool `json:"auto_translate,omitempty"`
}

type TranslationProviderPrefs struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled,omitempty"`
	// Endpoint is a public base URL. Authentication belongs in secure storage.
	Endpoint     string `json:"endpoint,omitempty"`
	Model        string `json:"model,omitempty"`
	Region       string `json:"region,omitempty"`
	CredentialID string `json:"credential_id,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	APIVersion   string `json:"api_version,omitempty"`
	// AuthMode is api-key (default) or bearer.
	AuthMode   string `json:"auth_mode,omitempty"`
	ResourceID string `json:"resource_id,omitempty"`
	// QueryTokenID references an optional DeepLX query token in secure storage.
	QueryTokenID   string  `json:"query_token_id,omitempty"`
	Temperature    float64 `json:"temperature,omitempty"`
	MaxTokens      int     `json:"max_tokens,omitempty"`
	ContextLength  int     `json:"context_length,omitempty"`
	TimeoutSeconds int     `json:"timeout_seconds,omitempty"`
	Stream         bool    `json:"stream,omitempty"`
	// HeaderCredentials maps additional HTTP header names to secure storage references.
	HeaderCredentials map[string]string `json:"header_credentials,omitempty"`
}

// Validate checks fields that are shared by all providers before persistence.
func (prefs TranslationPrefs) Validate() error {
	if prefs.CacheRetentionSeconds < 0 {
		return fmt.Errorf("translation cache retention must be non-negative")
	}
	for index, provider := range prefs.Providers {
		if provider.Temperature < 0 || provider.Temperature > 2 || provider.MaxTokens < 0 || provider.ContextLength < 0 || provider.TimeoutSeconds < 0 || provider.TimeoutSeconds > 600 {
			return fmt.Errorf("translation provider %d: invalid generation settings", index+1)
		}
		if !validTranslationEndpoint(provider.Endpoint) {
			return fmt.Errorf("translation provider %d: expected an HTTP(S) base URL without user information, query, or fragment", index+1)
		}
	}
	return nil
}

func validTranslationEndpoint(value string) bool {
	if value == "" {
		return true
	}
	endpoint, err := url.Parse(value)
	if err != nil || endpoint == nil {
		return false
	}
	return endpoint.Hostname() != "" && (endpoint.Scheme == "http" || endpoint.Scheme == "https") &&
		endpoint.User == nil && !endpoint.ForceQuery && endpoint.RawQuery == "" && !strings.Contains(value, "#")
}

// normalizeLoaded disables providers with invalid endpoints so the rest of the
// preferences remain usable and an empty endpoint cannot select a default server.
func (prefs *TranslationPrefs) normalizeLoaded() {
	switch prefs.DisplayMode {
	case TranslationDisplayReplace, TranslationDisplayBilingual:
	default:
		prefs.DisplayMode = TranslationDisplayReplace
	}
	prefs.TargetLanguage = strings.TrimSpace(prefs.TargetLanguage)
	prefs.CacheRetentionSeconds = max(0, prefs.CacheRetentionSeconds)
	for index := range prefs.Providers {
		provider := &prefs.Providers[index]
		if !validTranslationEndpoint(provider.Endpoint) {
			provider.Enabled = false
			provider.Endpoint = ""
		}
	}
	prefs.Rooms = normalizeTranslationRooms(prefs.Rooms)
}

func normalizeTranslationRooms(rooms map[string]RoomTranslationPrefs) map[string]RoomTranslationPrefs {
	for roomID, room := range rooms {
		room.SourceLanguage = strings.TrimSpace(room.SourceLanguage)
		room.TargetLanguage = strings.TrimSpace(room.TargetLanguage)
		room.SendTargetLanguage = strings.TrimSpace(room.SendTargetLanguage)
		if roomID == "" || (room.SourceLanguage == "" && room.TargetLanguage == "" && room.SendTargetLanguage == "" && !room.AutoTranslate) {
			delete(rooms, roomID)
			continue
		}
		rooms[roomID] = room
	}
	if len(rooms) == 0 {
		return nil
	}
	return rooms
}
