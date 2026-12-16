// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"crychic/internal/translation"
)

func (provider *httpProvider) deepLXBatch(ctx context.Context, source, target string, texts []string) ([]translation.TranslatedSegment, error) {
	credential, err := provider.credential(ctx)
	if err != nil {
		return nil, err
	}
	endpoint := provider.endpoint
	if !strings.HasSuffix(endpoint, "/translate") {
		endpoint += "/translate"
	}
	if provider.prefs.QueryTokenID != "" {
		token, err := provider.queryCredential()
		if err != nil {
			return nil, err
		}
		parsed, err := url.Parse(endpoint)
		if err != nil {
			return nil, provider.configurationError("invalid DeepLX endpoint")
		}
		query := parsed.Query()
		query.Set("token", token)
		parsed.RawQuery = query.Encode()
		endpoint = parsed.String()
	}
	if source == "" {
		source = "auto"
	}
	source = deepLSource(source)
	payload := map[string]string{"text": texts[0], "source_lang": source, "target_lang": target}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, provider.configurationError("encode DeepLX request failed")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(encoded))
	if err != nil {
		return nil, provider.configurationError("construct DeepLX request failed")
	}
	request.Header.Set("Content-Type", "application/json")
	if credential != "" {
		request.Header.Set("Authorization", "Bearer "+credential)
	}
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	var response struct {
		Code           int     `json:"code"`
		Data           *string `json:"data"`
		SourceLanguage string  `json:"source_lang"`
		TargetLanguage string  `json:"target_lang"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, provider.responseError("invalid DeepLX response")
	}
	if response.Code != http.StatusOK {
		kind := translation.ErrorResponse
		switch {
		case response.Code == 401 || response.Code == 403:
			kind = translation.ErrorCredentials
		case response.Code == 429:
			kind = translation.ErrorRateLimited
		case response.Code == 456:
			kind = translation.ErrorQuota
		case response.Code >= 500:
			kind = translation.ErrorTemporary
		}
		return nil, &translation.Error{Kind: kind, ProviderID: provider.id, StatusCode: response.Code}
	}
	if response.Data == nil || (response.TargetLanguage != "" && !strings.EqualFold(response.TargetLanguage, target)) {
		return nil, provider.responseError("unexpected DeepLX translation")
	}
	detected := detectedLanguage(source)
	if source == "auto" {
		detected = detectedLanguage(response.SourceLanguage)
	}
	return []translation.TranslatedSegment{{Text: *response.Data, SourceLanguage: detected}}, nil
}

func (provider *httpProvider) queryTokenError() error {
	return &translation.Error{Kind: translation.ErrorCredentials, ProviderID: provider.id, Err: errors.New("DeepLX query credential is missing or unavailable")}
}

func (provider *httpProvider) queryCredential() (string, error) {
	if provider.secrets == nil {
		return "", provider.queryTokenError()
	}
	token, found, err := provider.secrets.Get(provider.prefs.QueryTokenID)
	if err != nil || !found || strings.TrimSpace(token) == "" {
		return "", provider.queryTokenError()
	}
	return token, nil
}
