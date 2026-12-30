// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"strings"
	"time"

	"crychic/internal/config"
	"crychic/internal/secretstore"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
)

const (
	GoogleCloudID      = "google-cloud"
	AzureTranslatorID  = "azure-translator"
	DeepLID            = "deepl"
	DeepLXID           = "deeplx"
	OllamaID           = "ollama"
	LMStudioID         = "lmstudio"
	OpenAICompatibleID = "openai-compatible"
)

var googleResourcePart = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// TokenSource supplies a current Google Advanced OAuth token. Implementations
// own refresh and cancellation, allowing the application to reuse its auth flow.
type TokenSource func(context.Context) (string, error)

// NewConfigured creates one provider instance from persisted public settings.
func NewConfigured(prefs config.TranslationProviderPrefs, secrets secretstore.Store, client *http.Client, tokens TokenSource) (translation.Provider, error) {
	if prefs.ID == "" {
		return nil, &translation.Error{Kind: translation.ErrorInvalidRequest, Err: errors.New("provider ID is required")}
	}
	if err := (config.TranslationPrefs{Providers: []config.TranslationProviderPrefs{prefs}}).Validate(); err != nil {
		return nil, &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: prefs.ID, Err: err}
	}
	if prefs.AuthMode != "" && prefs.AuthMode != "api-key" && prefs.AuthMode != "bearer" {
		return nil, &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: prefs.ID, Err: errors.New("unknown authentication mode")}
	}
	prefs.HeaderCredentials = maps.Clone(prefs.HeaderCredentials)
	for name, reference := range prefs.HeaderCredentials {
		if !validExtraHeader(name) || reference == "" {
			return nil, &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: prefs.ID}
		}
	}
	provider := &httpProvider{id: prefs.ID, prefs: prefs, secrets: secrets, client: providerClient(client), tokens: tokens}
	if prefs.Kind == AppleTranslateID {
		return newConfiguredAppleTranslate(prefs.ID)
	}
	switch prefs.Kind {
	case GoogleWebID:
		provider.endpoint = "https://translate.googleapis.com/translate_a/t"
		provider.batch = provider.googleBatch
		provider.htmlBatch = provider.googleBatch
	case MicrosoftEdgeID:
		provider.endpoint = "https://edge.microsoft.com/translate/translatetext"
		provider.batch = provider.edgeBatch
	case GoogleCloudID:
		if prefs.APIVersion != "" && prefs.APIVersion != "v2" && prefs.APIVersion != "v3" {
			return nil, provider.configurationError("unsupported Google API version")
		}
		if prefs.APIVersion == "v3" {
			if !googleResourcePart.MatchString(prefs.ProjectID) || (prefs.Region != "" && !googleResourcePart.MatchString(prefs.Region)) {
				return nil, provider.configurationError("Google Advanced requires a project and a valid location")
			}
			if prefs.AuthMode != "bearer" {
				return nil, provider.configurationError("Google Advanced requires bearer authentication")
			}
			provider.endpoint = "https://translation.googleapis.com"
			if prefs.Region != "" && prefs.Region != "global" {
				provider.endpoint = "https://" + prefs.Region + "-translation.googleapis.com"
			}
		} else {
			provider.endpoint = "https://translation.googleapis.com"
		}
		provider.maxCharacters, provider.maxSegments = 30000, 128
		provider.batch = provider.googleCloudBatch
		provider.htmlBatch = provider.googleCloudHTMLBatch
	case AzureTranslatorID:
		if prefs.APIVersion != "" && prefs.APIVersion != "3.0" {
			return nil, provider.configurationError("unsupported Azure API version")
		}
		provider.endpoint = "https://api.cognitive.microsofttranslator.com"
		provider.maxCharacters, provider.maxSegments = 50000, 1000
		provider.batch = provider.azureBatch
		provider.htmlBatch = provider.azureHTMLBatch
	case DeepLID:
		provider.endpoint = "https://api.deepl.com"
		provider.maxCharacters, provider.maxSegments = 8000, 50
		provider.batch = provider.deepLBatch
		provider.htmlBatch = provider.deepLHTMLBatch
	case DeepLXID:
		if prefs.Endpoint == "" {
			return nil, provider.configurationError("DeepLX requires a service endpoint")
		}
		provider.maxCharacters, provider.maxSegments = 1500, 1
		provider.batch = provider.deepLXBatch
	case OllamaID, LMStudioID, OpenAICompatibleID:
		switch prefs.Kind {
		case OllamaID:
			provider.endpoint = "http://localhost:11434"
		case LMStudioID:
			provider.endpoint = "http://localhost:1234/v1"
		default:
			provider.endpoint = "https://api.openai.com/v1"
		}
		seconds := prefs.TimeoutSeconds
		if seconds == 0 {
			seconds = 120
		}
		if client == nil || client.Timeout == 0 || prefs.TimeoutSeconds > 0 {
			provider.client.Timeout = time.Duration(seconds) * time.Second
		}
	default:
		return nil, provider.configurationError("unknown provider kind")
	}
	if prefs.Endpoint != "" {
		provider.endpoint = strings.TrimRight(prefs.Endpoint, "/")
	}
	return provider, nil
}

func (provider *httpProvider) configurationError(message string) error {
	return &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: provider.id, Err: errors.New(message)}
}

func (provider *httpProvider) kind() string {
	if provider.prefs.Kind != "" {
		return provider.prefs.Kind
	}
	return provider.id
}

func (provider *httpProvider) requiresCredentials() bool {
	return provider.kind() == GoogleCloudID || provider.kind() == AzureTranslatorID || provider.kind() == DeepLID
}

func (provider *httpProvider) credential(ctx context.Context) (string, error) {
	if !provider.requiresCredentials() && provider.prefs.CredentialID == "" {
		return "", nil
	}
	var value string
	var err error
	var found bool
	if provider.kind() == GoogleCloudID && provider.prefs.AuthMode == "bearer" && provider.tokens != nil {
		value, err = provider.tokens(ctx)
		found = value != ""
	} else if provider.secrets != nil && provider.prefs.CredentialID != "" {
		value, found, err = provider.secrets.Get(provider.prefs.CredentialID)
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || !found || strings.TrimSpace(value) == "" || strings.ContainsAny(value, "\r\n") {
		return "", &translation.Error{Kind: translation.ErrorCredentials, ProviderID: provider.id, Err: errors.New("translation credential is missing or unavailable")}
	}
	return value, nil
}

// Configure atomically publishes enabled instances after every configuration validates.
// Reselect the provider on the manager after publishing changed settings.
func (registry *Registry) Configure(prefs []config.TranslationProviderPrefs, secrets secretstore.Store, client *http.Client, tokens TokenSource) error {
	next, failures := configuredRegistry(prefs, secrets, client, tokens)
	for _, settings := range prefs {
		if err := failures[settings.ID]; err != nil {
			return err
		}
	}
	registry.mutex.Lock()
	defer registry.mutex.Unlock()
	registry.providers = next.providers
	return nil
}

// A failed override must hide the built-in provider with the same ID.
func configuredRegistry(prefs []config.TranslationProviderPrefs, secrets secretstore.Store, client *http.Client, tokens TokenSource) (*Registry, map[string]error) {
	return configuredRegistryWithOffline(prefs, secrets, client, tokens, nil, nil)
}

func configuredRegistryWithOffline(prefs []config.TranslationProviderPrefs, secrets secretstore.Store, client *http.Client, tokens TokenSource, offlineCatalog *offline.Catalog, offlineRuntime *offline.Runtime) (*Registry, map[string]error) {
	registry := NewRegistry(client)
	if offlineCatalog != nil && offlineRuntime != nil {
		registry.providers[OfflineID] = NewOffline(offlineCatalog, offlineRuntime)
	}
	failures := make(map[string]error)
	enabledCount := make(map[string]int)
	for _, settings := range prefs {
		id := settings.ID
		if settings.Enabled {
			enabledCount[id]++
		}
	}
	for _, settings := range prefs {
		id := settings.ID
		switch {
		case !settings.Enabled:
			continue
		case enabledCount[id] > 1:
			failures[id] = &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: id, Err: errors.New("duplicate provider ID")}
			continue
		}
		var provider translation.Provider
		var err error
		if settings.Kind == OfflineID {
			if offlineCatalog == nil || offlineRuntime == nil {
				err = &translation.Error{Kind: translation.ErrorUnavailable, ProviderID: id, Err: errors.New("offline translation is not configured")}
			} else {
				provider = newOfflineProvider(id, offlineCatalog, offlineRuntime)
			}
		} else {
			provider, err = NewConfigured(settings, secrets, client, tokens)
		}
		if err != nil {
			failures[id] = err
			continue
		}
		registry.providers[id] = provider
	}
	for id := range failures {
		delete(registry.providers, id)
	}
	return registry, failures
}
