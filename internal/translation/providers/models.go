// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"slices"
	"strings"

	"crychic/internal/translation"
)

func isLLMKind(kind string) bool {
	return kind == OllamaID || kind == LMStudioID || kind == OpenAICompatibleID
}

// ModelLister exposes models reported by a configured translation service.
type ModelLister interface {
	Models(context.Context) ([]string, error)
}

func (provider *httpProvider) llmRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, provider.endpoint+path, strings.NewReader(string(body)))
	if err != nil {
		return nil, provider.configurationError("construct model request failed")
	}
	credential, err := provider.credential(ctx)
	if err != nil {
		return nil, err
	}
	if credential != "" {
		request.Header.Set("Authorization", "Bearer "+credential)
	}
	for name, reference := range provider.prefs.HeaderCredentials {
		if provider.secrets == nil {
			return nil, provider.configurationError("invalid additional header configuration")
		}
		value, found, err := provider.secrets.Get(reference)
		if err != nil || !found || strings.ContainsAny(value, "\r\n") {
			return nil, &translation.Error{Kind: translation.ErrorCredentials, ProviderID: provider.id}
		}
		request.Header.Set(name, value)
	}
	request.Header.Set("Content-Type", "application/json")
	return request, nil
}

func validExtraHeader(name string) bool {
	if name == "" {
		return false
	}
	for _, character := range name {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-') {
			return false
		}
	}
	switch strings.ToLower(name) {
	case "host", "content-length", "transfer-encoding", "connection", "content-type", "authorization":
		return false
	}
	return true
}

func (provider *httpProvider) Models(ctx context.Context) ([]string, error) {
	if !isLLMKind(provider.kind()) {
		return nil, provider.configurationError("provider does not expose models")
	}
	path := "/models"
	if provider.kind() == OllamaID {
		path = "/api/tags"
	}
	request, err := provider.llmRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	body, err := provider.send(request)
	if err != nil {
		return nil, err
	}
	var response struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &response) != nil {
		return nil, provider.responseError("invalid model list")
	}
	models := make([]string, 0)
	if provider.kind() == OllamaID {
		if response.Models == nil {
			return nil, provider.responseError("missing model list")
		}
		for _, model := range response.Models {
			name := model.Name
			if name == "" {
				name = model.Model
			}
			if name != "" {
				models = append(models, name)
			}
		}
	} else {
		if response.Data == nil {
			return nil, provider.responseError("missing model list")
		}
		for _, model := range response.Data {
			if model.ID != "" {
				models = append(models, model.ID)
			}
		}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}

func (provider *httpProvider) llmAvailability(ctx context.Context) translation.Availability {
	if provider.prefs.Model == "" {
		return translation.Availability{Status: translation.ModelRequired}
	}
	// Hosted gateways can hide their catalogs while still accepting model requests.
	if provider.kind() == OpenAICompatibleID {
		return translation.Availability{Status: translation.Available}
	}
	models, err := provider.Models(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return translation.Availability{Status: translation.Unavailable, Err: ctx.Err()}
		}
		status := translation.ServiceRequired
		var failure *translation.Error
		if errors.As(err, &failure) && failure.Kind == translation.ErrorCredentials {
			status = translation.CredentialsRequired
		}
		return translation.Availability{Status: status, Err: err}
	}
	for _, model := range models {
		if model == provider.prefs.Model || provider.kind() == OllamaID && model == provider.prefs.Model+":latest" {
			return translation.Availability{Status: translation.Available}
		}
	}
	return translation.Availability{Status: translation.ModelRequired}
}
