// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
			_ = json.NewEncoder(w).Encode(map[string]any{"data": records})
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
	app := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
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

	// Zero-config connection test reports missing model before download.
	ui.Press("id:translation-zero-config-test")
	settleTranslation(t, ui, "text:Please download the translation model")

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

	// Navigate back to Translation root and verify offline privacy subtitle in English and zh-Hans.
	ui.Press("label:Back")
	ui.Settle()
	ui.Find("text:Messages you translate are processed on this device. Language models are downloaded only when you install them.")
	ui.Find("text:Offline Translation")

	ui.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	ui.Settle()
	ui.Find("text:离线翻译")
	ui.Find("text:主动翻译的消息仅在本地设备处理，不会发送给第三方。语言模型仅在您手动安装时下载。")
}

func TestMessageTranslationMissingModelOpensSettingsServiceSubpage(t *testing.T) {
	app, ui, translator, _ := newTranslationTestApp(t)
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	t.Cleanup(rt.Close)
	cat := offline.NewCatalog(offline.CatalogConfig{Root: modelsDir})
	app.SetOfflineTranslation(cat, rt)
	app.selectTranslationProvider(providers.OfflineID)
	app.translator = translator

	translator.failure = &translation.Error{
		Kind:       translation.ErrorModelRequired,
		ProviderID: providers.OfflineID,
	}

	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	<-translator.calls
	translator.results <- ""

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
	translator.failure = &translation.Error{
		Kind:       translation.ErrorUnavailable,
		ProviderID: providers.OfflineID,
	}

	ui.RightClick("text:Hello world")
	ui.Settle()
	ui.Press("text:Translate")
	ui.Settle()
	<-translator.calls
	translator.results <- ""

	settleTranslation(t, ui, "text:Translation service unavailable")
	if ui.Exists("id:translation-error-open-settings") {
		t.Fatal("non-model translation error should not show Open settings button")
	}
}
