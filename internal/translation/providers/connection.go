// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"

	"crychic/internal/translation"
)

// CheckConnection makes an explicit translation request, which may consume quota.
// Callers invoke this only when the user requests a connection test.
func CheckConnection(ctx context.Context, provider translation.Provider, pair translation.LanguagePair) error {
	availability := provider.Availability(ctx, pair)
	if err := availability.ErrorFor(provider.ID()); err != nil {
		return err
	}
	request := translation.Request{Languages: pair, Format: translation.TextPlain, Segments: []translation.Segment{{Text: "Hello"}}}
	result, err := provider.Translate(ctx, request)
	if err != nil {
		return err
	}
	if err := result.ValidateAgainst(request); err != nil {
		return err
	}
	if result.Segments[0].Text == "" {
		return &translation.Error{Kind: translation.ErrorResponse, ProviderID: provider.ID(), Err: errors.New("empty connection-test translation")}
	}
	return nil
}
