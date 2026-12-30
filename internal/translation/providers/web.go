// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"net/http"

	"crychic/internal/config"
	"crychic/internal/secretstore"
	"crychic/internal/translation"
	"crychic/internal/translation/text"
)

// Default web-service batches are bounded in UTF-16 code units.
const maxBatchCharacters = 4000
const maxBatchSegments = 100

type httpProvider struct {
	id            string
	endpoint      string
	client        *http.Client
	batch         func(context.Context, string, string, []string) ([]translation.TranslatedSegment, error)
	htmlBatch     func(context.Context, string, string, []string) ([]translation.TranslatedSegment, error)
	prefs         config.TranslationProviderPrefs
	secrets       secretstore.Store
	tokens        TokenSource
	maxCharacters int
	maxSegments   int
}

func (provider *httpProvider) ID() string { return provider.id }

func (provider *httpProvider) SupportsTaggedHTML() bool {
	return provider.htmlBatch != nil || isLLMKind(provider.kind())
}

func (provider *httpProvider) Availability(ctx context.Context, pair translation.LanguagePair) translation.Availability {
	if err := ctx.Err(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	for _, value := range []translation.Language{pair.Source, pair.Target} {
		if _, err := serviceLanguage(value, provider.kind()); err != nil {
			return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
		}
	}
	if pair.Target == "" {
		return translation.Availability{Status: translation.UnsupportedLanguagePair}
	}
	if _, err := provider.credential(ctx); err != nil {
		return translation.Availability{Status: translation.CredentialsRequired, Err: err}
	}
	if provider.kind() == DeepLXID && provider.prefs.QueryTokenID != "" {
		if _, err := provider.queryCredential(); err != nil {
			return translation.Availability{Status: translation.CredentialsRequired, Err: err}
		}
	}
	if isLLMKind(provider.kind()) {
		return provider.llmAvailability(ctx)
	}
	if provider.kind() == DeepLID {
		return provider.deepLAvailability(ctx, pair)
	}
	return translation.Availability{Status: translation.Available}
}

func (provider *httpProvider) Translate(ctx context.Context, request translation.Request) (translation.Result, error) {
	if err := request.Validate(); err != nil {
		return translation.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return translation.Result{}, err
	}
	if request.Format == translation.TextHTML {
		var tagged func(context.Context, translation.Request) (translation.Result, error)
		if provider.SupportsTaggedHTML() {
			tagged = provider.TranslateTaggedHTML
		}
		return translation.TranslateHTMLWithTagged(ctx, provider.id, request, provider.Translate, tagged)
	}
	return provider.translateRequest(ctx, request, provider.batch, true)
}

func (provider *httpProvider) TranslateTaggedHTML(ctx context.Context, request translation.Request) (translation.Result, error) {
	if err := request.Validate(); err != nil {
		return translation.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return translation.Result{}, err
	}
	if !provider.SupportsTaggedHTML() {
		return translation.Result{}, &translation.Error{Kind: translation.ErrorResponse, ProviderID: provider.id, Err: text.ErrTaggedHTMLMismatch}
	}
	request.Format = translation.TextHTML
	return provider.translateRequest(ctx, request, provider.htmlBatch, false)
}

func (provider *httpProvider) translateRequest(
	ctx context.Context,
	request translation.Request,
	batchFn func(context.Context, string, string, []string) ([]translation.TranslatedSegment, error),
	allowSplit bool,
) (translation.Result, error) {
	if isLLMKind(provider.kind()) {
		return provider.translateLLM(ctx, request)
	}
	if request.Context != "" {
		return translation.Result{}, &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: provider.id, Err: errors.New("provider does not accept surrounding context")}
	}
	source, err := serviceLanguage(request.Languages.Source, provider.kind())
	if err != nil {
		return translation.Result{}, err
	}
	target, err := serviceLanguage(request.Languages.Target, provider.kind())
	if err != nil {
		return translation.Result{}, err
	}

	texts := make([]string, len(request.Segments))
	for i, segment := range request.Segments {
		texts[i] = segment.Text
	}
	translated, err := provider.translateTexts(ctx, source, target, texts, batchFn, allowSplit)
	if err != nil {
		return translation.Result{}, err
	}
	return translation.Result{
		Languages: translation.LanguagePair{Source: translation.CommonSource(translated), Target: request.Languages.Target},
		Segments:  translated,
	}, nil
}

func (provider *httpProvider) translateTexts(
	ctx context.Context,
	source, target string,
	texts []string,
	batchFn func(context.Context, string, string, []string) ([]translation.TranslatedSegment, error),
	allowSplit bool,
) ([]translation.TranslatedSegment, error) {
	characterLimit := provider.maxCharacters
	if characterLimit == 0 {
		characterLimit = maxBatchCharacters
	}
	segmentLimit := provider.maxSegments
	if segmentLimit == 0 {
		segmentLimit = maxBatchSegments
	}
	var chunks []string
	var owners []int
	for index, segmentText := range texts {
		if !allowSplit && utf16Length(segmentText) > characterLimit {
			return nil, text.ErrTaggedHTMLMismatch
		}
		for _, chunk := range splitText(segmentText, characterLimit) {
			chunks = append(chunks, chunk)
			owners = append(owners, index)
		}
	}
	output := make([]translation.TranslatedSegment, len(texts))
	for start := 0; start < len(chunks); {
		end, characters := start, 0
		for end < len(chunks) && end-start < segmentLimit {
			size := utf16Length(chunks[end])
			if end > start && characters+size > characterLimit {
				break
			}
			characters += size
			end++
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := batchFn(ctx, source, target, chunks[start:end])
		if err != nil {
			return nil, err
		}
		if len(batch) != end-start {
			return nil, provider.responseError("unexpected translation segment count")
		}
		for index, segment := range batch {
			if start+index >= len(owners) {
				return nil, provider.responseError("unexpected translation segment index")
			}
			owner := owners[start+index]
			output[owner].Text += segment.Text
			if output[owner].SourceLanguage == "" {
				output[owner].SourceLanguage = segment.SourceLanguage
			}
		}
		start = end
	}
	return output, nil
}

func utf16Length(value string) int {
	length := 0
	for _, character := range value {
		length++
		if character > 0xffff {
			length++
		}
	}
	return length
}

func splitText(text string, limit int) []string {
	var chunks []string
	start, units := 0, 0
	for index, character := range text {
		size := 1
		if character > 0xffff {
			size = 2
		}
		if units+size > limit {
			chunks = append(chunks, text[start:index])
			start, units = index, 0
		}
		units += size
	}
	return append(chunks, text[start:])
}
