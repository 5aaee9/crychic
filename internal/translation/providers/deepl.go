// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strings"

	"crychic/internal/translation"
)

func (provider *httpProvider) deepLEndpoint(credential string) string {
	if provider.prefs.Endpoint != "" {
		return provider.endpoint
	}
	if strings.HasSuffix(credential, ":fx") {
		return "https://api-free.deepl.com"
	}
	return "https://api.deepl.com"
}

func deepLSource(language string) string {
	base, _, _ := strings.Cut(language, "-")
	return base
}

func (provider *httpProvider) deepLBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.deepLBatchWithFormat(ctx, source, target, texts, false)
}

func (provider *httpProvider) deepLHTMLBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	return provider.deepLBatchWithFormat(ctx, source, target, texts, true)
}

func (provider *httpProvider) deepLBatchWithFormat(ctx context.Context, source, target string, texts []string, isHTML bool) ([]translation.TranslatedSegment, error) {
	credential, err := provider.credential(ctx)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"text": texts, "target_lang": target}
	if isHTML {
		payload["tag_handling"] = "html"
	}
	if source != "" {
		payload["source_lang"] = deepLSource(source)
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, provider.configurationError("encode DeepL request failed")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.deepLEndpoint(credential)+"/v2/translate", bytes.NewReader(encoded))
	if err != nil {
		return nil, provider.configurationError("construct DeepL request failed")
	}
	request.Header.Set("Authorization", "DeepL-Auth-Key "+credential)
	request.Header.Set("Content-Type", "application/json")
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	var response struct {
		Translations []struct {
			Text                   *string `json:"text"`
			DetectedSourceLanguage string  `json:"detected_source_language"`
		} `json:"translations"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Translations) != len(texts) {
		return nil, provider.responseError("unexpected DeepL response shape")
	}
	result := make([]translation.TranslatedSegment, len(texts))
	for index, row := range response.Translations {
		if row.Text == nil {
			return nil, provider.responseError("missing DeepL translated text")
		}
		detected := detectedLanguage(row.DetectedSourceLanguage)
		if source != "" {
			detected = detectedLanguage(source)
		}
		if detected == "" {
			return nil, provider.responseError("invalid DeepL detected language")
		}
		result[index] = translation.TranslatedSegment{Text: *row.Text, SourceLanguage: detected}
	}
	return result, nil
}

func (provider *httpProvider) deepLAvailability(ctx context.Context, pair translation.LanguagePair) translation.Availability {
	credential, err := provider.credential(ctx)
	if err != nil {
		return translation.Availability{Status: translation.CredentialsRequired, Err: err}
	}
	for _, selection := range []struct {
		kind  string
		value translation.Language
	}{{"source", pair.Source}, {"target", pair.Target}} {
		if selection.value == "" {
			continue
		}
		wanted, err := serviceLanguage(selection.value, DeepLID)
		if err != nil {
			return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
		}
		if selection.kind == "source" {
			wanted = deepLSource(wanted)
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.deepLEndpoint(credential)+"/v2/languages?type="+selection.kind, nil)
		if err != nil {
			return translation.Availability{Status: translation.Unavailable, Err: provider.configurationError("construct DeepL languages request failed")}
		}
		request.Header.Set("Authorization", "DeepL-Auth-Key "+credential)
		body, err := provider.send(request)
		if err != nil {
			status := translation.Unavailable
			var failure *translation.Error
			if errors.As(err, &failure) && failure.Kind == translation.ErrorCredentials {
				status = translation.CredentialsRequired
			}
			return translation.Availability{Status: status, Err: err}
		}
		var languages []struct {
			Language string `json:"language"`
		}
		if json.Unmarshal(body, &languages) != nil {
			return translation.Availability{Status: translation.Unavailable, Err: provider.responseError("invalid DeepL language list")}
		}
		found := false
		for _, language := range languages {
			if strings.EqualFold(language.Language, wanted) {
				found = true
				break
			}
		}
		if !found {
			return translation.Availability{Status: translation.UnsupportedLanguagePair}
		}
	}
	return translation.Availability{Status: translation.Available}
}
