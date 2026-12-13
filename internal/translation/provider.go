// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package translation defines the contracts shared by translation providers.
package translation

import "context"

// Provider translates text using one configured service. Implementations honor
// cancellation and return results in request order. Translate implementations
// classify retryable errors explicitly with ErrorTemporary or ErrorRateLimited.
type Provider interface {
	ID() string
	Availability(context.Context, LanguagePair) Availability
	Translate(context.Context, Request) (Result, error)
}

// Registry resolves a configured provider by its stable identifier.
type Registry interface {
	Provider(id string) (Provider, bool)
}
