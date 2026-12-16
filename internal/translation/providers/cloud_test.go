// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/translation"
)

func TestCloudRequestsAndSecureCredentialRefresh(t *testing.T) {
	for _, test := range []struct{ kind, version, auth string }{
		{GoogleCloudID, "v2", "api-key"}, {GoogleCloudID, "v3", "bearer"}, {AzureTranslatorID, "3.0", "api-key"}, {AzureTranslatorID, "3.0", "bearer"},
	} {
		t.Run(test.kind+test.version+test.auth, func(t *testing.T) {
			secrets := &secretstoretest.Memory{}
			if err := secrets.Set("translation-test", "first-synthetic-key"); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				count := calls.Add(1)
				credential := "first-synthetic-key"
				if count == 2 {
					credential = "second-synthetic-key"
				}
				if request.Method != "POST" || request.URL.Query().Has("key") {
					t.Error("invalid cloud request method or query credential")
				}
				if test.auth == "bearer" {
					if request.Header.Get("Authorization") != "Bearer "+credential {
						t.Error("invalid bearer credential")
					}
				} else if test.kind == GoogleCloudID {
					if request.Header.Get("X-Goog-Api-Key") != credential {
						t.Error("invalid Google key")
					}
				} else if request.Header.Get("Ocp-Apim-Subscription-Key") != credential {
					t.Error("invalid Azure key")
				}
				if test.kind == AzureTranslatorID {
					if request.URL.Path != "/translate" || request.URL.Query().Get("to") != "fr" || request.URL.Query().Get("api-version") != "3.0" || request.URL.Query().Get("textType") != "plain" {
						t.Error("invalid Azure endpoint parameters")
					}
					if request.Header.Get("Ocp-Apim-Subscription-Region") != "eastus" {
						t.Error("missing Azure region")
					}
					var payload []struct {
						Text string `json:"Text"`
					}
					if err := json.UnmarshalRead(request.Body, &payload); err != nil || len(payload) != 2 || payload[0].Text != "Hello" {
						t.Error("invalid Azure body")
					}
					io.WriteString(writer, `[{"detectedLanguage":{"language":"en"},"translations":[{"text":"Bonjour","to":"fr"}]},{"detectedLanguage":{"language":"en"},"translations":[{"text":"Au revoir","to":"fr"}]}]`)
					return
				}
				var payload map[string]any
				if err := json.UnmarshalRead(request.Body, &payload); err != nil {
					t.Error(err)
				}
				if test.version == "v3" {
					if request.URL.Path != "/v3/projects/project-test/locations/eastus:translateText" || payload["mimeType"] != "text/plain" || payload["targetLanguageCode"] != "fr" {
						t.Errorf("invalid Google Advanced request: %s %+v", request.URL.Path, payload)
					}
					if !reflect.DeepEqual(payload["contents"], []any{"Hello", "Goodbye"}) {
						t.Error("invalid Google Advanced contents")
					}
					io.WriteString(writer, `{"translations":[{"translatedText":"Bonjour","detectedLanguageCode":"en"},{"translatedText":"Au revoir","detectedLanguageCode":"en"}]}`)
				} else {
					if request.URL.Path != "/language/translate/v2" || payload["target"] != "fr" || payload["format"] != "text" {
						t.Error("invalid Google Basic request")
					}
					if !reflect.DeepEqual(payload["q"], []any{"Hello", "Goodbye"}) {
						t.Error("invalid Google Basic contents")
					}
					io.WriteString(writer, `{"data":{"translations":[{"translatedText":"Bonjour &amp; salut","detectedSourceLanguage":"en"},{"translatedText":"Au revoir","detectedSourceLanguage":"en"}]}}`)
				}
			}))
			defer server.Close()
			prefs := config.TranslationProviderPrefs{ID: "custom-instance", Kind: test.kind, APIVersion: test.version, AuthMode: test.auth, ProjectID: "project-test", Region: "eastus", CredentialID: "translation-test", Endpoint: server.URL}
			provider, err := NewConfigured(prefs, secrets, server.Client(), nil)
			if err != nil {
				t.Fatal(err)
			}
			for index := 0; index < 2; index++ {
				result, err := provider.Translate(t.Context(), basicRequest())
				if err != nil {
					t.Fatal(err)
				}
				want := "Bonjour"
				if test.kind == GoogleCloudID && test.version == "v2" {
					want = "Bonjour & salut"
				}
				if result.Segments[0].Text != want || result.Segments[1].Text != "Au revoir" || result.Languages.Source != "en" {
					t.Fatalf("unexpected result: %+v", result)
				}
				if err := secrets.Set("translation-test", "second-synthetic-key"); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestGoogleAdvancedTokenSource(t *testing.T) {
	var tokenCalls atomic.Int32
	var requestCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestCalls.Add(1)
		if request.Header.Get("Authorization") != "Bearer current-test-token" {
			t.Error("missing refreshed token")
		}
		io.WriteString(writer, `{"translations":[{"translatedText":"Bonjour","detectedLanguageCode":"en"},{"translatedText":"Au revoir","detectedLanguageCode":"en"}]}`)
	}))
	defer server.Close()
	prefs := config.TranslationProviderPrefs{ID: "google-v3", Kind: GoogleCloudID, APIVersion: "v3", AuthMode: "bearer", ProjectID: "test", Endpoint: server.URL}
	provider, err := NewConfigured(prefs, nil, server.Client(), func(ctx context.Context) (string, error) { tokenCalls.Add(1); return "current-test-token", ctx.Err() })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Translate(t.Context(), basicRequest()); err != nil {
		t.Fatal(err)
	}
	if tokenCalls.Load() != 1 || requestCalls.Load() != 1 {
		t.Fatal("token source was bypassed")
	}
}

func TestCloudMissingCredentialsAndRedactedFailures(t *testing.T) {
	for _, kind := range []string{GoogleCloudID, AzureTranslatorID} {
		prefs := config.TranslationProviderPrefs{ID: kind, Kind: kind, CredentialID: "missing"}
		provider, err := NewConfigured(prefs, &secretstoretest.Memory{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if availability := provider.Availability(t.Context(), basicRequest().Languages); availability.Status != translation.CredentialsRequired {
			t.Fatalf("availability: %+v", availability)
		}
		_, err = provider.Translate(t.Context(), basicRequest())
		requireError(t, err, translation.ErrorCredentials)
	}
	for _, test := range []struct {
		kind   string
		status int
		body   string
		want   translation.ErrorKind
	}{
		{GoogleCloudID, 403, `{"error":{"errors":[{"reason":"dailyLimitExceeded"}],"message":"private text"}}`, translation.ErrorQuota},
		{GoogleCloudID, 403, `{"error":{"errors":[{"reason":"rateLimitExceeded"}]}}`, translation.ErrorRateLimited},
		{GoogleCloudID, 401, "private text", translation.ErrorCredentials},
		{AzureTranslatorID, 403, `{"error":{"code":403001}}`, translation.ErrorQuota},
		{AzureTranslatorID, 400, `{"error":{"code":400035}}`, translation.ErrorUnsupportedLanguage},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(test.status)
			io.WriteString(writer, test.body)
		}))
		secrets := &secretstoretest.Memory{}
		secrets.Set("key", "synthetic-test-key")
		provider, err := NewConfigured(config.TranslationProviderPrefs{ID: test.kind, Kind: test.kind, CredentialID: "key", Endpoint: server.URL}, secrets, server.Client(), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Translate(t.Context(), basicRequest())
		failure := requireError(t, err, test.want)
		if failure.StatusCode != test.status || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "synthetic") {
			t.Fatalf("error = %v", err)
		}
		server.Close()
	}
}

func TestConfigureRegistryIsAtomicAndRemovesDisabledProviders(t *testing.T) {
	registry := NewRegistry(nil)
	good := config.TranslationProviderPrefs{ID: "custom", Kind: GoogleCloudID, Enabled: true}
	if err := registry.Configure([]config.TranslationProviderPrefs{good}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, found := registry.Provider("custom"); !found {
		t.Fatal("configured provider missing")
	}
	bad := config.TranslationProviderPrefs{ID: "bad", Kind: "unknown", Enabled: true}
	if err := registry.Configure([]config.TranslationProviderPrefs{bad}, nil, nil, nil); err == nil {
		t.Fatal("invalid configuration accepted")
	}
	if _, found := registry.Provider("custom"); !found {
		t.Fatal("failed configuration lost existing provider")
	}
	good.Enabled = false
	if err := registry.Configure([]config.TranslationProviderPrefs{good}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, found := registry.Provider("custom"); found {
		t.Fatal("disabled provider survived registry replacement")
	}
}

func TestConfiguredProviderValidation(t *testing.T) {
	for _, prefs := range []config.TranslationProviderPrefs{
		{ID: "test", Kind: GoogleCloudID, APIVersion: "v3", AuthMode: "bearer"},
		{ID: "test", Kind: GoogleCloudID, APIVersion: "v3", ProjectID: "project", AuthMode: "api-key"},
		{ID: "test", Kind: AzureTranslatorID, APIVersion: "bad"},
		{ID: "test", Kind: GoogleCloudID, APIVersion: "v3", AuthMode: "bearer", ProjectID: "project", Region: "injected.example.org/path"},
	} {
		_, err := NewConfigured(prefs, nil, nil, nil)
		requireError(t, err, translation.ErrorInvalidRequest)
	}
	_, err := NewConfigured(config.TranslationProviderPrefs{ID: "test", Kind: GoogleCloudID}, nil, nil, func(context.Context) (string, error) { return "", errors.New("unused") })
	if err != nil {
		t.Fatal(err)
	}
}
