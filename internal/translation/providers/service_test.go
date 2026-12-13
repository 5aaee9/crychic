// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"crychic/internal/config"
	"crychic/internal/translation"
)

func TestServiceIsolatesConfigurationErrors(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "working.example.org" {
			t.Errorf("unexpected request to %s", request.URL.Host)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[["Bonjour","en"],["Au revoir","en"]]`))}, nil
	})}
	prefs := config.TranslationPrefs{DefaultProvider: "broken", Providers: []config.TranslationProviderPrefs{
		{ID: "broken", Kind: DeepLXID, Enabled: true},
		{ID: "working", Kind: GoogleWebID, Enabled: true, Endpoint: "https://working.example.org"},
		{ID: GoogleWebID, Kind: DeepLXID, Enabled: true},
		{ID: MicrosoftEdgeID, Kind: AzureTranslatorID, APIVersion: "bad", Enabled: true},
		{ID: "duplicate", Kind: GoogleWebID, Enabled: true},
		{ID: "duplicate", Kind: MicrosoftEdgeID, Enabled: true},
	}}
	service, err := NewService(prefs, nil, client)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	message := translation.MessageRef{RoomID: "room", EventID: "event"}
	for _, id := range []string{prefs.DefaultProvider, GoogleWebID, MicrosoftEdgeID, "duplicate"} {
		_, err := service.Translate(t.Context(), id, message, basicRequest(), true)
		failure := requireError(t, err, translation.ErrorInvalidRequest)
		if failure.ProviderID != id || failure.Err == nil {
			t.Fatalf("%s: %v", id, err)
		}
		if id == "broken" && !strings.Contains(err.Error(), "DeepLX requires a service endpoint") {
			t.Fatalf("lost configuration error: %v", err)
		}
	}
	result, err := service.Translate(t.Context(), "working", message, basicRequest(), false)
	if err != nil || result.Segments[0].Text != "Bonjour" {
		t.Fatalf("working provider: %+v, %v", result, err)
	}
	draft, err := service.TranslateText(t.Context(), "working", basicRequest())
	if err != nil || draft.Segments[0].Text != "Bonjour" {
		t.Fatalf("working provider TranslateText: %+v, %v", draft, err)
	}
}
