// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"fmt"
	"time"
)

// ErrorKind identifies a failure that callers can handle consistently.
type ErrorKind string

const (
	ErrorInvalidRequest      ErrorKind = "invalid_request"
	ErrorCredentials         ErrorKind = "credentials"
	ErrorTemporary           ErrorKind = "temporary"
	ErrorUnavailable         ErrorKind = "unavailable"
	ErrorServiceRequired     ErrorKind = "service_required"
	ErrorUnsupportedLanguage ErrorKind = "unsupported_language"
	ErrorModelRequired       ErrorKind = "model_required"
	ErrorRateLimited         ErrorKind = "rate_limited"
	ErrorQuota               ErrorKind = "quota"
	ErrorResponse            ErrorKind = "response"
)

// Error preserves a failure for diagnostics. Providers should redact secrets and request text before wrapping an error.
type Error struct {
	Kind       ErrorKind
	ProviderID string
	// Language optionally identifies the missing language model when Kind is ErrorModelRequired.
	Language Language
	Err      error
	// RetryAfter is the minimum delay requested by the provider, when known.
	RetryAfter time.Duration
	// StatusCode records an HTTP failure when the provider uses HTTP.
	StatusCode int
}

func (err *Error) Error() string {
	prefix := "translation"
	if err.ProviderID != "" {
		prefix = fmt.Sprintf("translation provider %q", err.ProviderID)
	}
	if err.StatusCode != 0 {
		prefix = fmt.Sprintf("%s (HTTP %d)", prefix, err.StatusCode)
	}
	if err.Err != nil {
		return fmt.Sprintf("%s: %s: %v", prefix, err.Kind, err.Err)
	}
	return fmt.Sprintf("%s: %s", prefix, err.Kind)
}

func (err *Error) Unwrap() error { return err.Err }
