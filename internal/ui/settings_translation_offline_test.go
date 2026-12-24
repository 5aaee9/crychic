// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
	"crychic/internal/translation/providers"
)

func makeOfflineTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	type zstBlob struct {
		raw        []byte
		compressed []byte
		compHash   string
		decompHash string
	}
	makeBlob := func(payload string) zstBlob {
		raw := []byte(payload)
		var buf bytes.Buffer
		zw, err := zstd.NewWriter(&buf)
		if err != nil {
			t.Fatalf("zstd.NewWriter: %v", err)
		}
		if _, err := zw.Write(raw); err != nil {
			t.Fatalf("zstd write: %v", err)
		}
		if err := zw.Close(); err != nil {
			t.Fatalf("zstd close: %v", err)
		}
		comp := buf.Bytes()
		ch := sha256.Sum256(comp)
		dh := sha256.Sum256(raw)
		return zstBlob{
			raw:        raw,
			compressed: comp,
			compHash:   hex.EncodeToString(ch[:]),
			decompHash: hex.EncodeToString(dh[:]),
		}
	}

	makeRec := func(src, tgt, fileType, name, loc string, b zstBlob) map[string]any {
		return map[string]any{
			"name":             name,
			"sourceLanguage":   src,
			"targetLanguage":   tgt,
			"fileType":         fileType,
			"version":          "3.0",
			"architecture":     "base-memory",
			"decompressedHash": b.decompHash,
			"decompressedSize": len(b.raw),
			"attachment": map[string]any{
				"hash":     b.compHash,
				"size":     len(b.compressed),
				"filename": name + ".zst",
				"location": loc,
				"mimetype": "application/zstd",
			},
		}
	}

	jaModelEnJa := makeBlob(strings.Repeat("ja-en-model", 128))
	jaVocabEnJa := makeBlob("ja-en-vocab")
	jaModelJaEn := makeBlob(strings.Repeat("en-ja-model", 128))
	jaVocabJaEn := makeBlob("en-ja-vocab")
	daModelEnDa := makeBlob(strings.Repeat("en-da-model", 64))
	daVocabEnDa := makeBlob("en-da-vocab")
	daModelDaEn := makeBlob(strings.Repeat("da-en-model", 64))
	daVocabDaEn := makeBlob("da-en-vocab")

	blobs := map[string][]byte{
		"en-ja/model.zst": jaModelEnJa.compressed,
		"en-ja/vocab.zst": jaVocabEnJa.compressed,
		"ja-en/model.zst": jaModelJaEn.compressed,
		"ja-en/vocab.zst": jaVocabJaEn.compressed,
		"en-da/model.zst": daModelEnDa.compressed,
		"en-da/vocab.zst": daVocabEnDa.compressed,
		"da-en/model.zst": daModelDaEn.compressed,
		"da-en/vocab.zst": daVocabDaEn.compressed,
	}

	records := []map[string]any{
		makeRec("en", "ja", "model", "model.enja.intgemm.alphas.bin", "en-ja/model.zst", jaModelEnJa),
		makeRec("en", "ja", "vocab", "vocab.enja.spm", "en-ja/vocab.zst", jaVocabEnJa),
		makeRec("ja", "en", "model", "model.jaen.intgemm.alphas.bin", "ja-en/model.zst", jaModelJaEn),
		makeRec("ja", "en", "vocab", "vocab.jaen.spm", "ja-en/vocab.zst", jaVocabJaEn),
		makeRec("en", "da", "model", "model.enda.intgemm.alphas.bin", "en-da/model.zst", daModelEnDa),
		makeRec("en", "da", "vocab", "vocab.enda.spm", "en-da/vocab.zst", daVocabEnDa),
		makeRec("da", "en", "model", "model.daen.intgemm.alphas.bin", "da-en/model.zst", daModelDaEn),
		makeRec("da", "en", "vocab", "vocab.daen.spm", "da-en/vocab.zst", daVocabDaEn),
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/records":
			_ = json.MarshalEncode(jsontext.NewEncoder(w), map[string]any{"data": records})
		case strings.HasPrefix(r.URL.Path, "/cdn/"):
			loc := strings.TrimPrefix(r.URL.Path, "/cdn/")
			data, ok := blobs[loc]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTranslationSettingsOfflineModelsInstallSearchRepairAndRemove(t *testing.T) {
	srv := makeOfflineTestServer(t)
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	t.Cleanup(rt.Close)
	cat := offline.NewCatalog(offline.CatalogConfig{
		Root:              modelsDir,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
		OnChange:          rt.Reset,
	})

	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.TargetLanguage = "ja"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app.SetOfflineTranslation(cat, rt)

	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()

	ui.Press("id:translation-service-row")
	ui.Settle()

	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Offline Translation")
	ui.Settle()

	if got := app.prefsStore.Get().Translation.DefaultProvider; got != providers.OfflineID {
		t.Fatalf("default provider = %q, want %s", got, providers.OfflineID)
	}

	// Catalog auto-refreshes on first open, showing summary, common languages, and toggle for extra languages.
	settleTranslation(t, ui, "id:offline-models-toggle-all")
	ui.Find("text:No languages installed")
	ui.Find("id:offline-model-download-ja")
	if ui.Exists("id:offline-model-row-da") {
		t.Fatal("extra language da should be hidden before expanding all languages")
	}

	// Offline Translation shows the Test translation panel instead of Test connection.
	if ui.Exists("id:translation-zero-config-test") {
		t.Fatal("offline translation should not show Test connection row")
	}
	ui.Find("id:translation-test-panel")

	// Install Japanese bidirectional pack.
	ui.Press("id:offline-model-download-ja")
	settleTranslation(t, ui, "id:offline-model-remove-ja")
	if status, _ := cat.CheckPair(offline.PairKey{Source: "en", Target: "ja"}); status != offline.ModelReady {
		t.Fatalf("en-ja status = %v, want ready", status)
	}

	// Expand all languages and filter for Danish.
	ui.Press("id:offline-models-toggle-all")
	ui.Settle()
	ui.Find("id:offline-model-row-da")
	ui.Type("id:offline-models-search", "dan")
	ui.Settle()
	ui.Find("id:offline-model-row-da")
	if ui.Exists("id:offline-model-row-ja") {
		t.Fatal("search filter did not hide non-matching language ja")
	}

	// Collapse back to common languages.
	ui.Press("id:offline-models-toggle-all")
	ui.Settle()
	ui.Find("id:offline-model-remove-ja")

	// Corrupt a downloaded model file, refresh, verify Repair button appears and repairs it.
	if err := os.WriteFile(filepath.Join(modelsDir, "en-ja", "model.enja.intgemm.alphas.bin"), []byte("bad"), 0o644); err != nil {
		t.Fatalf("corrupt model: %v", err)
	}
	ui.Press("id:offline-models-refresh")
	settleTranslation(t, ui, "id:offline-model-repair-ja")
	ui.Find("text:Model files damaged")

	ui.Press("id:offline-model-repair-ja")
	settleTranslation(t, ui, "id:offline-model-remove-ja")
	if ui.Exists("id:offline-model-repair-ja") {
		t.Fatal("repair button remained after successful repair")
	}

	// Remove Japanese pack.
	ui.Press("id:offline-model-remove-ja")
	settleTranslation(t, ui, "id:offline-model-download-ja")
	ui.Find("text:No languages installed")

	// Navigate back to Translation root and verify the offline provider in English and zh-Hans.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:translation-service-row >> text:Offline Translation")

	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	ui.Find("id:translation-service-row >> text:离线翻译")
}

func TestMessageTranslationMissingModelOpensSettingsServiceSubpage(t *testing.T) {
	app, ui, translator, _ := newTranslationTestApp(t)
	srv := makeOfflineTestServer(t)
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	t.Cleanup(rt.Close)
	cat := offline.NewCatalog(offline.CatalogConfig{
		Root:              modelsDir,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
	})
	app.SetOfflineTranslation(cat, rt)
	app.selectTranslationProvider(providers.OfflineID)
	app.translator = translator

	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	translator.nextCall(t)
	translator.failures <- &translation.Error{
		Kind:       translation.ErrorModelRequired,
		ProviderID: providers.OfflineID,
	}

	settleTranslation(t, ui, "id:translation-error-open-settings")
	ui.Find("text:Please download the translation model")

	// Clicking Open settings jumps straight to general > translation > translation-service.
	ui.Press("id:translation-error-open-settings")
	ui.Settle()
	ui.Find("id:translation-default-provider")
	ui.Find("id:offline-models-summary")

	// Back returns to the Translation page.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("id:translation-service-row")
}

func TestMessageTranslationNonModelErrorHidesOpenSettingsButton(t *testing.T) {
	_, ui, translator, _ := newTranslationTestApp(t)
	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	translator.nextCall(t)
	translator.failures <- &translation.Error{
		Kind:       translation.ErrorUnavailable,
		ProviderID: providers.OfflineID,
	}

	settleTranslation(t, ui, "text:Translation service unavailable")
	if ui.Exists("id:translation-error-open-settings") {
		t.Fatal("non-model translation error should not show Open settings button")
	}
}

func TestTranslationSettingsOfflineModelSourceExpander(t *testing.T) {
	srv := makeOfflineTestServer(t)
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	t.Cleanup(rt.Close)
	cat := offline.NewCatalog(offline.CatalogConfig{
		Root:              modelsDir,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
		OnChange:          rt.Reset,
	})

	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.DefaultProvider = providers.GoogleWebID
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app.SetOfflineTranslation(cat, rt)

	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()
	ui.Press("id:translation-service-row")
	ui.Settle()

	// Online provider shows Translation service info with documentation and EULA links.
	ui.Find("id:translation-service-info-toggle")
	ui.Find("text:Translation service info")
	if ui.Exists("id:translation-service-info-docs") {
		t.Fatal("service info details should start collapsed")
	}
	ui.Press("id:translation-service-info-toggle")
	ui.Settle()
	ui.Find("id:translation-service-info-docs")
	ui.Find("text:Documentation")
	ui.Find("id:translation-service-info-eula")
	ui.Find("text:EULA")

	// Local/custom LLM providers without docs or EULA hide the service info block.
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Ollama")
	ui.Settle()
	if ui.Exists("id:translation-service-info-toggle") {
		t.Fatal("service info row should be hidden when provider has no info")
	}

	// Offline provider shows Mozilla Firefox info.
	ui.Press("id:translation-default-provider")
	ui.Settle()
	ui.Press("text:Offline Translation")
	ui.Settle()

	ui.Find("id:translation-service-info-toggle")
	ui.Find("text:Translation service info")
	ui.Find("text:Mozilla Firefox (MPL-2.0)")
	if ui.Exists("id:offline-model-source-project") {
		t.Fatal("service info details should start collapsed")
	}

	ui.Press("id:translation-service-info-toggle")
	ui.Settle()

	ui.Find("id:offline-model-source-project")
	ui.Find("text:Mozilla Firefox Translations")
	ui.Find("id:offline-model-source-license")
	ui.Find("text:License")
	ui.Find("id:offline-model-source-model-server")
	ui.Find("text:firefox-settings-attachments.cdn.mozilla.net")
	ui.Find("id:offline-model-source-catalog-server")
	ui.Find("text:firefox.settings.services.mozilla.com")

	ui.Press("id:offline-model-source-copy-model-server")
	ui.Settle()
	if got := ui.Clipboard; got != "firefox-settings-attachments.cdn.mozilla.net" {
		t.Fatalf("model server clipboard = %q, want firefox-settings-attachments.cdn.mozilla.net", got)
	}

	ui.Press("id:offline-model-source-copy-catalog-server")
	ui.Settle()
	if got := ui.Clipboard; got != "firefox.settings.services.mozilla.com" {
		t.Fatalf("catalog server clipboard = %q, want firefox.settings.services.mozilla.com", got)
	}

	ui.Press("id:translation-service-info-toggle")
	ui.Settle()
	if ui.Exists("id:offline-model-source-project") {
		t.Fatal("service info details should collapse when toggled again")
	}
}

type stubOfflineTestProvider struct {
	translate func(context.Context, translation.Request) (translation.Result, error)
}

func (p stubOfflineTestProvider) ID() string { return providers.OfflineID }

func (p stubOfflineTestProvider) Availability(context.Context, translation.LanguagePair) translation.Availability {
	return translation.Availability{Status: translation.Available}
}

func (p stubOfflineTestProvider) Translate(ctx context.Context, req translation.Request) (translation.Result, error) {
	return p.translate(ctx, req)
}

func TestTranslationSettingsOfflineTestModelPlayground(t *testing.T) {
	origProvider := newOfflineTestProvider
	t.Cleanup(func() {
		newOfflineTestProvider = origProvider
	})

	calls := 0
	newOfflineTestProvider = func(*offline.Catalog, *offline.Runtime) translation.Provider {
		return stubOfflineTestProvider{
			translate: func(_ context.Context, req translation.Request) (translation.Result, error) {
				calls++
				if req.Segments[0].Text == "missing" {
					return translation.Result{}, &translation.Error{Kind: translation.ErrorModelRequired}
				}
				src := req.Languages.Source
				if src == "" {
					src = "en"
				}
				out := string(src) + "->" + string(req.Languages.Target) + ":" + req.Segments[0].Text
				return translation.Result{
					Languages: translation.LanguagePair{Source: src, Target: req.Languages.Target},
					Segments:  []translation.TranslatedSegment{{Text: out, SourceLanguage: src}},
				}, nil
			},
		}
	}

	srv := makeOfflineTestServer(t)
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	t.Cleanup(rt.Close)
	cat := offline.NewCatalog(offline.CatalogConfig{
		Root:              modelsDir,
		Client:            srv.Client(),
		RecordsURL:        srv.URL + "/records",
		AttachmentBaseURL: srv.URL + "/cdn/",
		OnChange:          rt.Reset,
	})

	prefs := config.DefaultPreferences()
	prefs.Translation.Enabled = true
	prefs.Translation.DefaultProvider = providers.OfflineID
	prefs.Translation.TargetLanguage = "ja"
	app := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), loggedInStoreForI18nTest())
	app.SetOfflineTranslation(cat, rt)

	ui := nsgotest.Start(t, app.Root, nsgotest.Size(1000, 760))
	app.openSettingsTab("translation")
	ui.Settle()
	ui.Press("id:translation-service-row")
	ui.Settle()

	settleTranslation(t, ui, "id:offline-model-download-ja")

	// Test translation section is visible directly without expanding a row.
	ui.Find("text:Test translation")
	ui.Find("id:translation-test-panel")

	// Install Japanese and verify it becomes available in the target picker live.
	ui.Press("id:offline-model-download-ja")
	settleTranslation(t, ui, "id:offline-model-remove-ja")

	// Typing should NOT auto-translate.
	if ui.Exists("text:Auto-detect") {
		t.Fatal("offline test source picker should not show Auto-detect")
	}
	ui.Type("id:translation-test-input", "Hello")
	ui.Settle()
	if calls != 0 || ui.Exists("id:translation-test-output") {
		t.Fatalf("typing should not auto-translate (calls=%d)", calls)
	}

	// Clicking the translate icon button runs translation and displays latency.
	ui.Press("id:translation-test-run")
	settleTranslation(t, ui, "text:en->ja:Hello")
	ui.Find("id:translation-test-latency")

	// Copy button copies translated output.
	ui.Press("id:translation-test-copy")
	ui.Settle()
	if got := ui.Clipboard; got != "en->ja:Hello" {
		t.Fatalf("clipboard = %q, want en->ja:Hello", got)
	}

	// Swap flips English <-> Japanese without auto-translating until the button is pressed.
	callsBeforeSwap := calls
	ui.Press("id:translation-test-swap")
	ui.Settle()
	if calls != callsBeforeSwap {
		t.Fatalf("swapping languages should not auto-translate (calls=%d, before=%d)", calls, callsBeforeSwap)
	}
	ui.Press("id:translation-test-run")
	settleTranslation(t, ui, "text:ja->en:Hello")

	// Error state renders inline after pressing translate.
	ui.Press("id:translation-test-clear")
	ui.Settle()
	if ui.Exists("id:translation-test-output") {
		t.Fatal("clearing input should clear translated output")
	}
	ui.Type("id:translation-test-input", "missing")
	ui.Press("id:translation-test-run")
	settleTranslation(t, ui, "text:Please download the translation model")
}
