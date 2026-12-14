// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/secretstore/secretstoretest"
	"crychic/internal/translation"
	"crychic/internal/translation/providers"
)

func TestTranslationSettingsSingleBackendAndTargetLanguage(t *testing.T) {
	secrets := &secretstoretest.Memory{}
	prefs := config.DefaultPreferences()
	app := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
	app.translationSecrets = secrets
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()

	// While disabled, only the toggle is shown; options and cache controls stay hidden.
	if ui.Exists("id:translation-display-mode") || ui.Exists("id:translation-target-language") || ui.Exists("id:translation-service-row") || ui.Exists("id:translation-clear-cache") {
		t.Fatal("disabled translation page exposed extra controls")
	}

	// Enabling translation reveals display mode, target language, and service subpage row.
	ui.Press("id:translation-enable-row >> role:switch")
	ui.Settle()
	ui.Find("id:translation-display-mode")
	ui.Find("id:translation-target-language")
	ui.Find("id:translation-service-row")
	if ui.Exists("id:translation-default-provider") || ui.Exists("id:translation-save-service") || ui.Exists("id:translation-clear-cache") {
		t.Fatal("translation root page showed inline provider forms or cache controls")
	}

	// Target language combo row persists BCP 47 tag.
	ui.Press("id:translation-target-language")
	ui.Settle()
	ui.Press("text:Français")
	ui.Settle()
	if got := app.prefsStore.Get().Translation.TargetLanguage; got != "fr" {
		t.Fatalf("target language = %q, want fr", got)
	}

	// Opening Service subpage exposes backend selection and provider-specific form.
	ui.Press("id:translation-service-row")
	ui.Settle()
	if ui.Exists("id:translation-save-service") || ui.Exists("text:Ollama") || ui.Exists("text:LM Studio") {
		t.Fatal("default zero-config backend showed extra provider forms")
	}

	// Switching to DeepL exposes only DeepL settings.
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:DeepL >> nth=0")
	ui.Settle()
	if got := app.prefsStore.Get().Translation.DefaultProvider; got != providers.DeepLID {
		t.Fatalf("default provider = %q, want deepl", got)
	}
	ui.Find("id:translation-save-service")
	if ui.Exists("text:Stream response") || ui.Exists("text:Project ID") {
		t.Fatal("DeepL view showed fields from other backends")
	}

	// Switching to Google Cloud and toggling v3 reveals Project ID and Region.
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Google Cloud Translation")
	ui.Settle()
	if ui.Exists("text:Project ID") {
		t.Fatal("Google Cloud v2 showed v3-only Project ID field")
	}
	ui.Press("text:v3")
	ui.Settle()
	ui.Find("text:Project ID")
	ui.Find("text:Bearer token")

	// Switching back to Microsoft Edge hides configurable form again, and Back returns with updated summary.
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Microsoft Edge Translate")
	ui.Settle()
	if ui.Exists("id:translation-save-service") {
		t.Fatal("zero-config Edge backend kept configurable form open")
	}
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:translation-service-row")
	ui.Find("text:Microsoft Edge Translate")
}

func TestTranslationModelSettingsSelectSaveAndProbe(t *testing.T) {
	var seenAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/api/tags" {
			json.NewEncoder(w).Encode(map[string]any{"models": []map[string]string{{"name": "translator:latest"}}})
			return
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": `{"translations":["Bonjour"],"source_language":"en"}`}, "done": true, "done_reason": "stop"})
	}))
	defer server.Close()
	secrets := &secretstoretest.Memory{}
	prefs := config.DefaultPreferences()
	app := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), nil)
	app.translationSecrets = secrets
	initial := config.TranslationProviderPrefs{ID: providers.OllamaID, Kind: providers.OllamaID, Endpoint: server.URL}
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.rootCx = cx
		app.initTranslation(cx, prefs.Translation)
		st := &settingsState{app: app, cx: cx}
		return st.translationProviderConfig(cx, initial)
	}, nsgotest.Size(500, 900))
	ui.Settle()

	// Typing an unsaved key lets Refresh models authenticate before saving.
	ui.Type("role:textbox >> nth=1", "synthetic-settings-key")
	ui.Press("id:translation-refresh-models-ollama")
	settleTranslation(t, ui, "text:Connected")
	if seenAuth != "Bearer synthetic-settings-key" {
		t.Fatalf("draft key auth = %q, want Bearer synthetic-settings-key", seenAuth)
	}

	ui.Press("id:translation-model-ollama")
	ui.Settle()
	ui.Press("text:translator:latest")
	ui.Settle()

	ui.Press("id:translation-save-service")
	settleTranslation(t, ui, "text:Access key saved")
	saved := app.prefsStore.Get().Translation
	if saved.DefaultProvider != providers.OllamaID || len(saved.Providers) != 1 || saved.Providers[0].Model != "translator:latest" || !saved.Providers[0].Enabled || saved.Providers[0].CredentialID == "" {
		t.Fatalf("saved translation prefs = %+v", saved)
	}
	value, found, err := secrets.Get(saved.Providers[0].CredentialID)
	if err != nil || !found || value != "synthetic-settings-key" {
		t.Fatal("settings credential was not saved in isolated secure store")
	}

	ui.Press("id:translation-test-connection")
	settleTranslation(t, ui, "text:Connected")

	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	ui.Find("text:测试连接")
}

type fakeAppleUIProvider struct {
	installed atomic.Bool
	prepared  atomic.Int32
	closed    atomic.Int32
	lastPair  atomic.Pointer[translation.LanguagePair]
}

func (p *fakeAppleUIProvider) ID() string { return providers.AppleTranslateID }

func (p *fakeAppleUIProvider) Availability(_ context.Context, _ translation.LanguagePair) translation.Availability {
	if !p.installed.Load() {
		return translation.Availability{Status: translation.ModelRequired}
	}
	return translation.Availability{Status: translation.Available}
}

func (p *fakeAppleUIProvider) Translate(_ context.Context, req translation.Request) (translation.Result, error) {
	if !p.installed.Load() {
		return translation.Result{}, &translation.Error{Kind: translation.ErrorModelRequired, ProviderID: providers.AppleTranslateID}
	}
	return translation.Result{
		Languages: translation.LanguagePair{Source: "en", Target: req.Languages.Target},
		Segments:  []translation.TranslatedSegment{{Text: "Bonjour", SourceLanguage: "en"}},
	}, nil
}

func (p *fakeAppleUIProvider) PrepareLanguage(_ context.Context, pair translation.LanguagePair) error {
	copyPair := pair
	p.lastPair.Store(&copyPair)
	p.prepared.Add(1)
	p.installed.Store(true)
	return nil
}

func (p *fakeAppleUIProvider) Close() error {
	p.closed.Add(1)
	return nil
}

func TestTranslationSettingsAppleTranslate(t *testing.T) {
	oldAvail := appleTranslateAvailable
	oldNew := newZeroConfigTranslationProvider
	t.Cleanup(func() {
		appleTranslateAvailable = oldAvail
		newZeroConfigTranslationProvider = oldNew
	})

	fake := &fakeAppleUIProvider{}
	appleTranslateAvailable = func() bool { return true }
	newZeroConfigTranslationProvider = func(prefs config.TranslationProviderPrefs) (translation.Provider, error) {
		if prefs.Kind == providers.AppleTranslateID {
			return fake, nil
		}
		return providers.NewConfigured(prefs, nil, nil, nil)
	}

	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "fr"
	app := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()

	ui.Find("text:Messages you translate are sent to the selected service.")
	ui.Press("id:translation-service-row")
	ui.Settle()
	if ui.Exists("id:translation-prepare-language") {
		t.Fatal("non-Apple zero-config backend showed Download language row")
	}

	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Apple Translate")
	ui.Settle()
	if got := app.prefsStore.Get().Translation.DefaultProvider; got != providers.AppleTranslateID {
		t.Fatalf("default provider = %q, want %s", got, providers.AppleTranslateID)
	}
	if ui.Exists("id:translation-save-service") {
		t.Fatal("Apple Translate should be a zero-config backend")
	}
	ui.Find("id:translation-zero-config-test")
	ui.Find("id:translation-prepare-language")

	// Before language installation, test reports ModelRequired and closes provider.
	ui.Press("id:translation-zero-config-test")
	settleTranslation(t, ui, "text:Download the translation model")

	// Explicit Download language triggers PrepareLanguage and marks Ready.
	ui.Press("id:translation-prepare-language")
	settleTranslation(t, ui, "text:Ready")
	if fake.prepared.Load() != 1 {
		t.Fatalf("PrepareLanguage calls = %d, want 1", fake.prepared.Load())
	}
	if pair := fake.lastPair.Load(); pair == nil || pair.Target != "fr" {
		t.Fatalf("PrepareLanguage pair = %+v, want target fr", pair)
	}

	// Subsequent test succeeds with Connected and closes all temporary instances.
	ui.Press("id:translation-zero-config-test")
	settleTranslation(t, ui, "text:Connected")
	if fake.closed.Load() != 3 {
		t.Fatalf("Close calls = %d, want 3", fake.closed.Load())
	}

	// Back on Translation root page, privacy subtitle reflects on-device processing.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("text:Messages you translate are processed on this device.")
	ui.Find("text:Apple Translate")
}
