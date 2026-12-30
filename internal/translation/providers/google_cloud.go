// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"html"
	"net/http"
	"net/url"

	"crychic/internal/translation"
)

func (provider *httpProvider) googleCloudBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.googleCloudBatchWithFormat(ctx, source, target, texts, false)
}

func (provider *httpProvider) googleCloudHTMLBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.googleCloudBatchWithFormat(ctx, source, target, texts, true)
}

func (provider *httpProvider) googleCloudBatchWithFormat(ctx context.Context, source, target string, texts []string, isHTML bool) ([]translation.TranslatedSegment, error) {
	credential, err := provider.credential(ctx)
	if err != nil {
		return nil, err
	}
	format := "text"
	mimeType := "text/plain"
	if isHTML {
		format = "html"
		mimeType = "text/html"
	}
	endpoint := provider.endpoint + "/language/translate/v2"
	payload := map[string]any{"q": texts, "target": target, "format": format}
	if source != "" {
		payload["source"] = source
	}
	if provider.prefs.Model != "" {
		payload["model"] = provider.prefs.Model
	}
	if provider.prefs.APIVersion == "v3" {
		location := provider.prefs.Region
		if location == "" {
			location = "global"
		}
		endpoint = provider.endpoint + "/v3/projects/" + url.PathEscape(provider.prefs.ProjectID) + "/locations/" + url.PathEscape(location) + ":translateText"
		payload = map[string]any{"contents": texts, "targetLanguageCode": target, "mimeType": mimeType}
		if source != "" {
			payload["sourceLanguageCode"] = source
		}
		if provider.prefs.Model != "" {
			payload["model"] = provider.prefs.Model
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, provider.configurationError("encode Google Cloud request failed")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, provider.configurationError("construct Google Cloud request failed")
	}
	request.Header.Set("Content-Type", "application/json")
	if provider.prefs.AuthMode == "bearer" {
		request.Header.Set("Authorization", "Bearer "+credential)
	} else {
		request.Header.Set("X-Goog-Api-Key", credential)
	}
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	type translatedRow struct {
		TranslatedText         *string `json:"translatedText"`
		DetectedSourceLanguage string  `json:"detectedSourceLanguage"`
		DetectedLanguageCode   string  `json:"detectedLanguageCode"`
	}
	var response struct {
		Data struct {
			Translations []translatedRow `json:"translations"`
		} `json:"data"`
		Translations []translatedRow `json:"translations"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, provider.responseError("invalid Google Cloud response")
	}
	rows := response.Data.Translations
	if provider.prefs.APIVersion == "v3" {
		rows = response.Translations
	}
	if len(rows) != len(texts) {
		return nil, provider.responseError("unexpected Google Cloud segment count")
	}
	result := make([]translation.TranslatedSegment, len(rows))
	for index, row := range rows {
		if row.TranslatedText == nil {
			return nil, provider.responseError("missing Google Cloud translated text")
		}
		detected := detectedLanguage(source)
		if source == "" {
			value := row.DetectedSourceLanguage
			if provider.prefs.APIVersion == "v3" {
				value = row.DetectedLanguageCode
			}
			detected = detectedLanguage(value)
			if detected == "" {
				return nil, provider.responseError("invalid Google Cloud detected language")
			}
		}
		text := *row.TranslatedText
		if provider.prefs.APIVersion != "v3" && !isHTML {
			text = html.UnescapeString(text)
		}
		result[index] = translation.TranslatedSegment{Text: text, SourceLanguage: detected}
	}
	return result, nil
}
