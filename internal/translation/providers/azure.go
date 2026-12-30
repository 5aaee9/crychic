// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net/http"
	"net/url"

	"crychic/internal/translation"
)

func (provider *httpProvider) azureBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.azureBatchWithType(ctx, source, target, texts, "plain")
}

func (provider *httpProvider) azureHTMLBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.azureBatchWithType(ctx, source, target, texts, "html")
}

func (provider *httpProvider) azureBatchWithType(ctx context.Context, source, target string, texts []string, textType string) ([]translation.TranslatedSegment, error) {
	credential, err := provider.credential(ctx)
	if err != nil {
		return nil, err
	}
	endpoint, err := url.Parse(provider.endpoint + "/translate")
	if err != nil {
		return nil, provider.configurationError("invalid Azure endpoint")
	}
	query := endpoint.Query()
	query.Set("api-version", "3.0")
	query.Set("to", target)
	query.Set("textType", textType)
	if source != "" {
		query.Set("from", source)
	}
	endpoint.RawQuery = query.Encode()
	input := make([]map[string]string, len(texts))
	for index, text := range texts {
		input[index] = map[string]string{"Text": text}
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, provider.configurationError("encode Azure request failed")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, provider.configurationError("construct Azure request failed")
	}
	request.Header.Set("Content-Type", "application/json")
	if provider.prefs.AuthMode == "bearer" {
		request.Header.Set("Authorization", "Bearer "+credential)
	} else {
		request.Header.Set("Ocp-Apim-Subscription-Key", credential)
	}
	if provider.prefs.Region != "" {
		request.Header.Set("Ocp-Apim-Subscription-Region", provider.prefs.Region)
	}
	if provider.prefs.ResourceID != "" {
		request.Header.Set("Ocp-Apim-ResourceId", provider.prefs.ResourceID)
	}
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	return provider.decodeMicrosoft(body, source, target, len(texts))
}

func (provider *httpProvider) decodeMicrosoft(body []byte, source, target string, count int) ([]translation.TranslatedSegment, error) {
	var rows []struct {
		DetectedLanguage struct {
			Language string `json:"language"`
		} `json:"detectedLanguage"`
		Translations []struct {
			Text *string `json:"text"`
			To   string  `json:"to"`
		} `json:"translations"`
	}
	if json.Unmarshal(body, &rows) != nil || len(rows) != count {
		return nil, provider.responseError("unexpected Microsoft response shape")
	}
	result := make([]translation.TranslatedSegment, len(rows))
	for index, row := range rows {
		if len(row.Translations) != 1 || row.Translations[0].Text == nil || row.Translations[0].To != target {
			return nil, provider.responseError("unexpected Microsoft translation")
		}
		detected := detectedLanguage(source)
		if source == "" {
			detected = detectedLanguage(row.DetectedLanguage.Language)
			if detected == "" {
				return nil, provider.responseError("invalid Microsoft detected language")
			}
		}
		result[index] = translation.TranslatedSegment{Text: *row.Translations[0].Text, SourceLanguage: detected}
	}
	return result, nil
}
