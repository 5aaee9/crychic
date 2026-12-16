// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/translation"
)

func TestDeepLSelectsFreeOrProAndMapsChinese(t *testing.T) {
	for _, test := range []struct{ credential, host string }{{"synthetic:fx", "api-free.deepl.com"}, {"synthetic-pro", "api.deepl.com"}} {
		secrets := &secretstoretest.Memory{}
		secrets.Set("deepl-test", test.credential)
		client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.Host != test.host || request.URL.Path != "/v2/translate" || request.Header.Get("Authorization") != "DeepL-Auth-Key "+test.credential {
				t.Errorf("incorrect DeepL endpoint or authentication")
			}
			var payload struct {
				Text   []string `json:"text"`
				Source string   `json:"source_lang"`
				Target string   `json:"target_lang"`
			}
			if err := json.UnmarshalRead(request.Body, &payload); err != nil {
				t.Error(err)
			}
			if payload.Source != "EN" || payload.Target != "ZH-HANS" || len(payload.Text) != 2 {
				t.Errorf("payload = %+v", payload)
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"translations":[{"text":"你好","detected_source_language":"EN"},{"text":"再见","detected_source_language":"EN"}]}`))}, nil
		})}
		provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "deepl-test", Kind: DeepLID, CredentialID: "deepl-test"}, secrets, client, nil)
		if err != nil {
			t.Fatal(err)
		}
		request := basicRequest()
		request.Languages = translation.LanguagePair{Source: "en-US", Target: "zh-Hans"}
		result, err := provider.Translate(t.Context(), request)
		if err != nil || result.Segments[0].Text != "你好" || result.Languages.Source != "en-US" {
			t.Fatalf("result = %+v, %v", result, err)
		}
	}
}

func TestDeepLAvailabilityChecksBothLanguages(t *testing.T) {
	secrets := &secretstoretest.Memory{}
	secrets.Set("key", "synthetic-key")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.URL.Path != "/v2/languages" || request.Header.Get("Authorization") != "DeepL-Auth-Key synthetic-key" {
			t.Error("invalid language query")
		}
		if request.URL.Query().Get("type") == "source" {
			io.WriteString(writer, `[{"language":"EN"}]`)
		} else {
			io.WriteString(writer, `[{"language":"FR"},{"language":"ZH-HANS"}]`)
		}
	}))
	defer server.Close()
	provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "deepl-test", Kind: DeepLID, CredentialID: "key", Endpoint: server.URL}, secrets, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if availability := provider.Availability(t.Context(), translation.LanguagePair{Source: "en-US", Target: "fr"}); availability.Status != translation.Available {
		t.Fatalf("available pair: %+v", availability)
	}
	if calls.Load() != 2 {
		t.Fatal("language lists were not checked")
	}
	if availability := provider.Availability(t.Context(), translation.LanguagePair{Target: "ja"}); availability.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("unsupported pair: %+v", availability)
	}
}

func TestDeepLErrorAndResponseValidation(t *testing.T) {
	for _, test := range []struct {
		status int
		body   string
		kind   translation.ErrorKind
	}{
		{401, "private authentication failure", translation.ErrorCredentials},
		{403, "private authentication failure", translation.ErrorCredentials},
		{456, "private quota response", translation.ErrorQuota},
		{429, "private limit response", translation.ErrorRateLimited},
		{200, `{"translations":[]}`, translation.ErrorResponse},
		{200, `{"translations":[{"text":null},{"text":"other"}]}`, translation.ErrorResponse},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(test.status)
			io.WriteString(writer, test.body)
		}))
		secrets := &secretstoretest.Memory{}
		secrets.Set("key", "synthetic-key")
		provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "deepl-test", Kind: DeepLID, CredentialID: "key", Endpoint: server.URL}, secrets, server.Client(), nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = provider.Translate(t.Context(), basicRequest())
		requireError(t, err, test.kind)
		if strings.Contains(err.Error(), "private") {
			t.Fatal("provider diagnostics leaked")
		}
		server.Close()
	}
}

func TestDeepLXCustomEndpointCredentialsAndLegacyResponse(t *testing.T) {
	secrets := &secretstoretest.Memory{}
	secrets.Set("header", "synthetic-api-key")
	secrets.Set("query", "synthetic-query-token")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.URL.Path != "/custom/translate" || request.URL.Query().Get("token") != "synthetic-query-token" || request.Header.Get("Authorization") != "Bearer synthetic-api-key" {
			t.Error("invalid DeepLX endpoint or credentials")
		}
		var payload struct {
			Text   string `json:"text"`
			Source string `json:"source_lang"`
			Target string `json:"target_lang"`
		}
		if err := json.UnmarshalRead(request.Body, &payload); err != nil {
			t.Error(err)
		}
		if payload.Source != "auto" || payload.Target != "FR" {
			t.Errorf("languages = %+v", payload)
		}
		json.MarshalEncode(jsontext.NewEncoder(writer), map[string]any{"code": 200, "data": "translated " + payload.Text})
	}))
	defer server.Close()
	prefs := config.TranslationProviderPrefs{ID: "private-deeplx", Kind: DeepLXID, Endpoint: server.URL + "/custom/translate", CredentialID: "header", QueryTokenID: "query"}
	provider, err := NewConfigured(prefs, secrets, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := provider.Translate(t.Context(), basicRequest())
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || result.Segments[0].Text != "translated Hello" || result.Segments[1].Text != "translated Goodbye" || result.Languages.Source != "" {
		t.Fatalf("result = %+v, calls = %d", result, calls.Load())
	}
}

func TestDeepLXAnonymousAndMissingConfiguredCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "" || request.URL.RawQuery != "" {
			t.Error("anonymous request included credentials")
		}
		io.WriteString(writer, `{"code":200,"data":"Bonjour","source_lang":"EN","target_lang":"FR"}`)
	}))
	defer server.Close()
	prefs := config.TranslationProviderPrefs{ID: "anonymous", Kind: DeepLXID, Endpoint: server.URL}
	provider, err := NewConfigured(prefs, nil, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	request := basicRequest()
	request.Segments = request.Segments[:1]
	result, err := provider.Translate(t.Context(), request)
	if err != nil || result.Languages.Source != "en" {
		t.Fatalf("result = %+v, %v", result, err)
	}
	prefs.QueryTokenID = "missing"
	provider, err = NewConfigured(prefs, &secretstoretest.Memory{}, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Translate(t.Context(), request)
	requireError(t, err, translation.ErrorCredentials)
}

func TestDeepLXEmbeddedFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		io.WriteString(writer, `{"code":429,"message":"private message"}`)
	}))
	defer server.Close()
	provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "deeplx", Kind: DeepLXID, Endpoint: server.URL}, nil, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Translate(t.Context(), basicRequest())
	failure := requireError(t, err, translation.ErrorRateLimited)
	if failure.StatusCode != 429 || strings.Contains(err.Error(), "private") {
		t.Fatalf("error = %v", err)
	}
}

func TestConnectionProbeUsesConfiguredProvider(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		io.WriteString(writer, `{"code":200,"data":"Bonjour","source_lang":"EN","target_lang":"FR"}`)
	}))
	defer server.Close()
	provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "probe", Kind: DeepLXID, Endpoint: server.URL}, nil, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckConnection(t.Context(), provider, translation.LanguagePair{Target: "fr"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("connection test skipped the provider request")
	}
}

func TestDeepLXEnforcesAnonymousCharacterLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.UnmarshalRead(request.Body, &payload); err != nil {
			t.Error(err)
		}
		if utf16Length(payload.Text) > 1500 {
			t.Error("DeepLX request exceeded anonymous limit")
		}
		json.MarshalEncode(jsontext.NewEncoder(writer), map[string]any{"code": 200, "data": payload.Text})
	}))
	defer server.Close()
	provider, err := NewConfigured(config.TranslationProviderPrefs{ID: "local", Kind: DeepLXID, Endpoint: server.URL}, nil, server.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	request := basicRequest()
	request.Segments = []translation.Segment{{Text: strings.Repeat("😀", 1600)}}
	result, err := provider.Translate(t.Context(), request)
	if err != nil || result.Segments[0].Text != request.Segments[0].Text {
		t.Fatalf("chunked translation failed: %v", err)
	}
}
