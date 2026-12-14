// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"

	"crychic/internal/translation/text"
)

// TranslateHTML keeps markup local. The manager calls it before checking
// availability; providers also support direct calls without a manager.
func TranslateHTML(ctx context.Context, providerID string, request Request, translate func(context.Context, Request) (Result, error)) (Result, error) {
	plain := request
	plain.Format = TextPlain
	plain.Segments = nil
	documents := make([]text.HTML, len(request.Segments))
	for i, segment := range request.Segments {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		doc, err := text.PrepareHTML(segment.Text)
		if err != nil {
			return Result{}, &Error{Kind: ErrorInvalidRequest, ProviderID: providerID, Err: err}
		}
		documents[i] = doc
		for _, s := range doc.Texts {
			plain.Segments = append(plain.Segments, Segment{Text: s})
		}
	}
	result := Result{Languages: request.Languages, Segments: make([]TranslatedSegment, len(documents))}
	var remaining []TranslatedSegment
	if len(plain.Segments) > 0 {
		translated, err := translate(ctx, plain)
		if err != nil {
			return Result{}, err
		}
		if err := translated.ValidateAgainst(plain); err != nil {
			return Result{}, &Error{Kind: ErrorResponse, ProviderID: providerID, Err: err}
		}
		result.Languages = translated.Languages
		remaining = translated.Segments
	}
	for i, doc := range documents {
		var nodes []TranslatedSegment
		if remaining != nil && len(doc.Texts) > 0 && len(remaining) >= len(doc.Texts) {
			nodes = remaining[:len(doc.Texts)]
			remaining = remaining[len(nodes):]
		}
		values := make([]string, len(nodes))
		for j, node := range nodes {
			values[j] = node.Text
		}
		restored, err := doc.Restore(values)
		if err != nil {
			return Result{}, &Error{Kind: ErrorResponse, ProviderID: providerID, Err: err}
		}
		result.Segments[i] = TranslatedSegment{Text: restored, SourceLanguage: CommonSource(nodes)}
	}
	return result, nil
}

// CommonSource reports the language shared by all translated segments.
func CommonSource(segments []TranslatedSegment) Language {
	var source Language
	for index, segment := range segments {
		if index == 0 {
			source = segment.SourceLanguage
		} else if source != segment.SourceLanguage {
			return ""
		}
	}
	return source
}
