// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"context"
	"errors"

	"crychic/internal/translation/text"
)

// TranslateHTML keeps markup local. The manager calls it before checking
// availability; providers also support direct calls without a manager.
func TranslateHTML(ctx context.Context, providerID string, request Request, translate func(context.Context, Request) (Result, error)) (Result, error) {
	return TranslateHTMLWithTagged(ctx, providerID, request, translate, nil)
}

// TranslateHTMLWithTagged attempts whole-sentence inline-tag HTML translation
// through translateTagged first when non-nil, validating every returned tag ID
// and translate="no" placeholder before restoring the original attributes and
// protected subtrees. If the provider alters or drops tags, it falls back
// automatically to plain-text segmented HTML translation via translatePlain.
func TranslateHTMLWithTagged(
	ctx context.Context,
	providerID string,
	request Request,
	translatePlain func(context.Context, Request) (Result, error),
	translateTagged func(context.Context, Request) (Result, error),
) (Result, error) {
	if translateTagged != nil {
		result, err := translateTaggedHTML(ctx, providerID, request, translateTagged)
		if err == nil {
			return result, nil
		}
		if !errors.Is(err, text.ErrTaggedHTMLMismatch) {
			return Result{}, err
		}
	}
	return translateSegmentedHTML(ctx, providerID, request, translatePlain)
}

// TranslateHTMLStrict translates Matrix HTML using inline tags only (without
// falling back to segmented plain text), returning an error wrapping
// text.ErrTaggedHTMLMismatch if the provider corrupts or drops any tag.
func TranslateHTMLStrict(
	ctx context.Context,
	providerID string,
	request Request,
	translateTagged func(context.Context, Request) (Result, error),
) (Result, error) {
	return translateTaggedHTML(ctx, providerID, request, translateTagged)
}

func translateTaggedHTML(ctx context.Context, providerID string, request Request, translateTagged func(context.Context, Request) (Result, error)) (Result, error) {
	tagged := request
	tagged.Format = TextHTML
	tagged.Segments = nil
	documents := make([]text.TaggedHTML, len(request.Segments))
	for i, segment := range request.Segments {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		doc, err := text.PrepareTaggedHTML(segment.Text)
		if err != nil {
			return Result{}, &Error{Kind: ErrorInvalidRequest, ProviderID: providerID, Err: err}
		}
		documents[i] = doc
		for _, s := range doc.Segments {
			tagged.Segments = append(tagged.Segments, Segment{Text: s})
		}
	}
	result := Result{Languages: request.Languages, Segments: make([]TranslatedSegment, len(documents))}
	var remaining []TranslatedSegment
	if len(tagged.Segments) > 0 {
		translated, err := translateTagged(ctx, tagged)
		if err != nil {
			return Result{}, err
		}
		if err := translated.ValidateAgainst(tagged); err != nil {
			return Result{}, &Error{Kind: ErrorResponse, ProviderID: providerID, Err: err}
		}
		result.Languages = translated.Languages
		remaining = translated.Segments
	}
	for i, doc := range documents {
		var nodes []TranslatedSegment
		if remaining != nil && len(doc.Segments) > 0 && len(remaining) >= len(doc.Segments) {
			nodes = remaining[:len(doc.Segments)]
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

func translateSegmentedHTML(ctx context.Context, providerID string, request Request, translate func(context.Context, Request) (Result, error)) (Result, error) {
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
