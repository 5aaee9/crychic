// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"crychic/internal/secretstore/secretstoretest"
)

func TestLoadPreferencesTranslationDefaults(t *testing.T) {
	for _, test := range []struct {
		name         string
		raw          string
		cacheEnabled bool
	}{
		{name: "existing preferences", raw: `{"language":"zh-Hans"}`, cacheEnabled: true},
		{name: "partial preferences", raw: `{"language":"zh-Hans","translation":{"target_language":" "}}`, cacheEnabled: true},
		{name: "explicit cache opt-out", raw: `{"language":"zh-Hans","translation":{"cache_enabled":false}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(test.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			prefs := mustReadLegacy(t, dir)
			want := TranslationPrefs{CacheEnabled: test.cacheEnabled}
			if prefs.Language != "zh-Hans" || !reflect.DeepEqual(prefs.Translation, want) {
				t.Fatalf("language = %q, translation = %+v; want zh-Hans, %+v", prefs.Language, prefs.Translation, want)
			}
		})
	}
}

func TestTranslationPreferencesPersistReferencesAndIsolateSnapshots(t *testing.T) {
	const credentialID = "translation/test-provider"
	const syntheticKey = "synthetic-key-for-test"
	secrets := &secretstoretest.Memory{}
	if err := secrets.Set(credentialID, syntheticKey); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db := openTestDB(t, dir)
	store := NewPrefsStore(db, DefaultPreferences())
	unsubscribe := store.Subscribe(func(snapshot Preferences) {
		snapshot.Translation.Providers[0].Model = "changed by subscriber"
		snapshot.Translation.Providers[0].HeaderCredentials["X-Route"] = "changed"
	})
	defer unsubscribe()
	want := TranslationPrefs{
		Enabled:               true,
		DisplayMode:           TranslationDisplayBilingual,
		DefaultProvider:       "workstation",
		TargetLanguage:        "zh-Hant",
		CacheEnabled:          false,
		CacheRetentionSeconds: 120,
		Providers: []TranslationProviderPrefs{{
			ID: "workstation", Kind: "openai-compatible", Enabled: true,
			Endpoint: "https://example.org/v1", Model: "translator", Region: "test-region", CredentialID: credentialID,
			ProjectID: "test-project", APIVersion: "v3", AuthMode: "bearer", ResourceID: "test-resource", QueryTokenID: "translation/query-test",
			Temperature: 0.3, MaxTokens: 2048, ContextLength: 8192, TimeoutSeconds: 120, Stream: true, HeaderCredentials: map[string]string{"X-Route": "translation/header"},
		}},
	}
	snapshot := store.Save(func(prefs *Preferences) {
		prefs.Translation = want
	})
	snapshot.Translation.Providers[0].Endpoint = "https://different.example.org"
	snapshot.Translation.Providers[0].HeaderCredentials["X-Route"] = "snapshot-change"
	store.Flush()
	loaded := reopenPrefs(t, db).Translation
	if current := store.Get().Translation; !reflect.DeepEqual(current, want) || !reflect.DeepEqual(loaded, want) {
		t.Fatalf("current = %+v, loaded = %+v; want %+v", current, loaded, want)
	}
	raw, err := os.ReadFile(filepath.Join(dir, settingsDBFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), syntheticKey) {
		t.Fatal("a credential value was persisted in preferences")
	}
	if value, found, err := secrets.Get(loaded.Providers[0].CredentialID); err != nil || !found || value != syntheticKey {
		t.Fatalf("saved reference could not resolve its credential: %v", err)
	}
}

func TestPrefsStoreRejectsCredentialBearingEndpoints(t *testing.T) {
	db := openTestDB(t, t.TempDir())
	store := NewPrefsStore(db, DefaultPreferences())
	var errs []error
	var mu sync.Mutex
	store.SetErrorHandler(func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	})
	for _, endpoint := range []string{
		"https://user@example.org/translate",
		"https://example.org/translate?token=synthetic-token",
		"https://example.org/translate#synthetic-token",
		"file:///tmp/translator",
	} {
		store.Save(func(prefs *Preferences) {
			prefs.Translation.Providers = []TranslationProviderPrefs{{Endpoint: endpoint}}
		})
		store.Flush()
		setting, _ := LookupSetting("translation.providers")
		raw, _ := marshalValue([]TranslationProviderPrefs{{Endpoint: endpoint}})
		if err := setting.Validate(raw); err == nil || strings.Contains(err.Error(), endpoint) || strings.Contains(err.Error(), "synthetic-") {
			t.Fatalf("invalid endpoint must produce a redacted error, got %v", err)
		}
	}
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(errs) == 4 })
	if got := reopenPrefs(t, db).Translation.Providers; len(got) != 0 {
		t.Fatalf("an invalid endpoint was saved: %+v", got)
	}
}

func TestLoadPreferencesDisablesProviderWithInvalidEndpoint(t *testing.T) {
	dir := t.TempDir()
	raw := `{"translation":{"default_provider":"gateway","cache_retention_seconds":-1,"providers":[{"id":"gateway","kind":"deeplx","enabled":true,"endpoint":"https://example.org?token=synthetic-token"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	prefs := mustReadLegacy(t, dir).Translation
	if prefs.DefaultProvider != "gateway" || prefs.CacheRetentionSeconds != 0 || len(prefs.Providers) != 1 {
		t.Fatalf("unexpected loaded translation preferences")
	}
	if provider := prefs.Providers[0]; provider.ID != "gateway" || provider.Enabled || provider.Endpoint != "" {
		t.Fatal("invalid endpoint survived loading or remained enabled")
	}

	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"translation":{"display_mode":"unknown"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := mustReadLegacy(t, dir).Translation.DisplayMode; got != TranslationDisplayReplace {
		t.Fatalf("unknown display_mode normalized to %q, want %q", got, TranslationDisplayReplace)
	}
}
