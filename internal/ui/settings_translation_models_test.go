// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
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
	ui.Find("id:translation-service-row >> text:Microsoft Edge Translate")
}

func TestTranslationModelSettingsSelectSaveAndProbe(t *testing.T) {
	var seenAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/api/tags" {
			json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"models": []map[string]string{{"name": "translator:latest"}}})
			return
		}
		if r.URL.Path != "/api/chat" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"message": map[string]string{"content": `{"translations":["Bonjour"],"source_language":"en"}`}, "done": true, "done_reason": "stop"})
	}))
	defer server.Close()
	secrets := &secretstoretest.Memory{}
	prefs := config.DefaultPreferences()
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), nil)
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

func TestTranslationModelSettingsSearch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		models := []map[string]string{
			{"id": "gpt-4o"},
			{"id": "gpt-4o-mini"},
			{"id": "vendor/custom-model"},
			{"id": "text-embedding-3-small"},
		}
		for i := range 40 {
			models = append(models, map[string]string{"id": fmt.Sprintf("model-%02d", i)})
		}
		json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"data": models})
	}))
	defer server.Close()

	prefs := config.DefaultPreferences()
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), nil)
	app.translationSecrets = &secretstoretest.Memory{}
	initial := config.TranslationProviderPrefs{
		ID: providers.OpenAICompatibleID, Kind: providers.OpenAICompatibleID,
		Endpoint: server.URL + "/v1", Model: "gpt-4o",
	}
	ui := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		app.rootCx = cx
		app.initTranslation(cx, prefs.Translation)
		return (&settingsState{app: app, cx: cx}).translationProviderConfig(cx, initial)
	}, nsgotest.Size(500, 900))
	ui.Settle()
	ui.Type("role:textbox >> nth=1", "synthetic-settings-key")
	ui.Press("id:translation-refresh-models-openai-compatible")
	settleTranslation(t, ui, "text:Connected")

	const menu = "id:translation-model-openai-compatible"
	const search = "id:translation-model-search-openai-compatible"
	ui.Press(menu)
	ui.Settle()
	ui.Find("role:menu >> text:gpt-4o-mini")
	ui.Find("role:menu >> text:vendor/custom-model")
	ui.ScrollIntoView("role:menu >> text:vendor/custom-model")
	ui.Settle()
	ui.Type(search, " GPT-4O ")
	ui.Settle()
	ui.Find("role:menu >> text:gpt-4o-mini")
	if ui.Exists("role:menu >> text:vendor/custom-model") {
		t.Fatal("model search did not hide non-matching model")
	}

	ui.Clear(search)
	ui.Type(search, "missing")
	ui.Settle()
	ui.Find("text:No matching models")
	if got := ui.Find("role:textbox >> nth=2").Text; got != "gpt-4o" {
		t.Fatalf("search changed selected model to %q", got)
	}
	if ui.Exists("role:menu >> text:gpt-4o-mini") {
		t.Fatal("empty search results still show a model")
	}
	ui.Press("label:Clear filter")
	ui.Settle()
	ui.Find("role:menu >> text:vendor/custom-model")

	ui.Type(search, "CUSTOM")
	ui.Settle()
	ui.Press("role:menu >> text:vendor/custom-model")
	ui.Settle()

	// Reopening the picker starts with a fresh search, not the previous filter.
	ui.Press(menu)
	ui.Settle()
	ui.Find("role:menu >> text:gpt-4o-mini")
	ui.Find("role:menu >> text:vendor/custom-model")
	ui.Key("escape")
	ui.Settle()
	if ui.Exists("role:menu") {
		t.Fatal("Escape did not dismiss the model picker")
	}

	ui.Press("id:translation-save-service")
	settleTranslation(t, ui, "text:Access key saved")
	saved := app.prefsStore.Get().Translation
	if len(saved.Providers) != 1 || saved.Providers[0].Model != "vendor/custom-model" {
		t.Fatalf("saved translation prefs = %+v", saved)
	}
}

type fakeAppleUIProvider struct{}

func (p *fakeAppleUIProvider) ID() string { return providers.AppleTranslateID }

func (p *fakeAppleUIProvider) Availability(_ context.Context, pair translation.LanguagePair) translation.Availability {
	if pair.Target == "sv" {
		return translation.Availability{Status: translation.UnsupportedLanguagePair}
	}
	return translation.Availability{Status: translation.Available}
}

func (p *fakeAppleUIProvider) Translate(_ context.Context, req translation.Request) (translation.Result, error) {
	return translation.Result{
		Languages: translation.LanguagePair{Source: "en", Target: req.Languages.Target},
		Segments:  []translation.TranslatedSegment{{Text: "Bonjour", SourceLanguage: "en"}},
	}, nil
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
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()

	ui.Press("id:translation-service-row")
	ui.Settle()

	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Apple Translate")
	ui.Settle()
	if got := app.prefsStore.Get().Translation.DefaultProvider; got != providers.AppleTranslateID {
		t.Fatalf("default provider = %q, want %s", got, providers.AppleTranslateID)
	}
	if ui.Exists("id:translation-save-service") || ui.Exists("id:translation-prepare-language") || ui.Exists("id:translation-service-info-toggle") {
		t.Fatal("Apple Translate should be a zero-config backend without extra rows or service info")
	}
	ui.Find("text:Test translation")
	ui.Find("id:translation-test-panel")

	ui.Type("id:translation-test-input", "Hello")
	ui.Settle()
	if ui.Exists("id:translation-test-output") {
		t.Fatal("typing should not auto-translate")
	}
	ui.Press("id:translation-test-run")
	settleTranslation(t, ui, "text:Bonjour")
	ui.Find("id:translation-test-latency")

	// Back on Translation root page, the service row names the active provider.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:translation-service-row >> text:Apple Translate")
}

type fakeTaggedUIProvider struct {
	corruptSecond bool
}

func (p *fakeTaggedUIProvider) ID() string { return providers.GoogleWebID }

func (p *fakeTaggedUIProvider) Availability(context.Context, translation.LanguagePair) translation.Availability {
	return translation.Availability{Status: translation.Available}
}

func (p *fakeTaggedUIProvider) SupportsTaggedHTML() bool { return true }

func (p *fakeTaggedUIProvider) Translate(_ context.Context, req translation.Request) (translation.Result, error) {
	segs := make([]translation.TranslatedSegment, len(req.Segments))
	for i, s := range req.Segments {
		segs[i] = translation.TranslatedSegment{Text: s.Text, SourceLanguage: req.Languages.Source}
	}
	return translation.Result{Languages: req.Languages, Segments: segs}, nil
}

func (p *fakeTaggedUIProvider) TranslateTaggedHTML(_ context.Context, req translation.Request) (translation.Result, error) {
	replies := []string{
		`What is the <b id="1">ultimate</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">experience</b>?`,
		`Open the editor at <a id="1">2:00 AM</a>, feeling <span id="2" translate="no">X0</span>, and write <b id="3">bold</b>`,
		`Nest a <b id="1">blockquote</b> inside a list`,
		`<del id="1">Go to bed early</del> Keep tinkering`,
	}
	if p.corruptSecond {
		replies[1] = "Open the editor at 2:00 AM without tags"
	}
	segs := make([]translation.TranslatedSegment, len(req.Segments))
	for i := range req.Segments {
		txt := req.Segments[i].Text
		if i < len(replies) {
			txt = replies[i]
		}
		segs[i] = translation.TranslatedSegment{Text: txt, SourceLanguage: "zh-Hans"}
	}
	return translation.Result{
		Languages: translation.LanguagePair{Source: "zh-Hans", Target: req.Languages.Target},
		Segments:  segs,
	}, nil
}

func TestTranslationSettingsFormattingCheck(t *testing.T) {
	oldNew := newZeroConfigTranslationProvider
	t.Cleanup(func() { newZeroConfigTranslationProvider = oldNew })

	fake := &fakeTaggedUIProvider{corruptSecond: true}
	newZeroConfigTranslationProvider = func(prefs config.TranslationProviderPrefs) (translation.Provider, error) {
		if prefs.Kind == providers.GoogleWebID {
			return fake, nil
		}
		return providers.NewConfigured(prefs, nil, nil, nil)
	}

	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.DefaultProvider = providers.GoogleWebID
	prefs.Translation.TargetLanguage = "en"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()

	ui.Press("id:translation-service-row")
	ui.Settle()

	ui.Find("id:translation-format-check-section")
	if ui.Exists("id:translation-format-check-list") {
		t.Fatal("formatting check list should start collapsed")
	}

	// First run: 3 of 4 preserved, item 1 reports altered formatting and raw reply.
	ui.Press("id:translation-format-check-run")
	settleTranslation(t, ui, "id:translation-format-check-failed-1")
	ui.Find("id:translation-format-check-list")
	if got := ui.Find("id:translation-format-check-summary").Text; got != "3 of 4 preserved" {
		t.Fatalf("summary = %q, want %q", got, "3 of 4 preserved")
	}
	ui.Find("id:translation-format-check-latency")
	if got := ui.Find("id:translation-format-check-raw-1").Text; got != "Open the editor at 2:00 AM without tags" {
		t.Fatalf("raw reply = %q", got)
	}

	// Second run: all 4 preserved and rendered rich preview replaces raw fallback.
	fake.corruptSecond = false
	ui.Press("id:translation-format-check-run")
	waitUntil(t, ui, "all 4 formatting examples preserved", func() bool {
		return ui.Find("id:translation-format-check-summary").Text == "Format preserved"
	})
	if ui.Exists("id:translation-format-check-failed-1") {
		t.Fatal("failure badge remained after all 4 examples preserved")
	}
	ui.Find("id:translation-format-check-preserved-1")
	ui.Find("id:translation-format-check-preview-1")
}
