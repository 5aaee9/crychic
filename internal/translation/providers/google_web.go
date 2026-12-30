// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/url"
	"strings"

	"crychic/internal/translation"
)

func NewGoogleWeb(client *http.Client) translation.Provider {
	provider := &httpProvider{id: GoogleWebID, endpoint: "https://translate.googleapis.com/translate_a/t", client: providerClient(client)}
	provider.batch = provider.googleBatch
	provider.htmlBatch = provider.googleBatch
	return provider
}

func (provider *httpProvider) googleBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	endpoint, err := url.Parse(provider.endpoint)
	if err != nil {
		return nil, provider.responseError("invalid Google endpoint")
	}
	query := endpoint.Query()
	query.Set("client", "dict-chrome-ex")
	query.Set("tl", target)
	if source == "" {
		query.Set("sl", "auto")
	} else {
		query.Set("sl", source)
	}
	endpoint.RawQuery = query.Encode()
	form := url.Values{"q": texts}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return nil, provider.responseError("construct Google request failed")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	var rows []jsontext.Value
	if err := json.Unmarshal(body, &rows); err != nil || len(rows) != len(texts) {
		return nil, provider.responseError("unexpected Google response shape")
	}
	segments := make([]translation.TranslatedSegment, len(rows))
	for index, row := range rows {
		if source != "" {
			var translated string
			if err := json.Unmarshal(row, &translated); err != nil || string(row) == "null" {
				return nil, provider.responseError("unexpected Google translation")
			}
			segments[index] = translation.TranslatedSegment{Text: translated, SourceLanguage: detectedLanguage(source)}
			continue
		}
		var values []jsontext.Value
		if err := json.Unmarshal(row, &values); err != nil || len(values) < 2 {
			return nil, provider.responseError("unexpected Google detected translation")
		}
		var translated, language string
		if json.Unmarshal(values[0], &translated) != nil || json.Unmarshal(values[1], &language) != nil || string(values[0]) == "null" {
			return nil, provider.responseError("unexpected Google translation fields")
		}
		detected := detectedLanguage(language)
		if detected == "" {
			return nil, provider.responseError("invalid Google detected language")
		}
		segments[index] = translation.TranslatedSegment{Text: translated, SourceLanguage: detected}
	}
	return segments, nil
}
