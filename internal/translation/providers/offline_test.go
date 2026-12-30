// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"crychic/internal/config"
	"crychic/internal/translation"
	"crychic/internal/translation/offline"
)

type fakeOfflineCatalog struct {
	readyPairs     map[offline.PairKey]bool
	supportedPairs map[offline.PairKey]bool
	inventory      []offline.LanguageInfo
}

func (f *fakeOfflineCatalog) CheckRoute(src, tgt string) (offline.RouteCheck, error) {
	normSrc, err := offline.NormalizeLanguage(src)
	if err != nil {
		return offline.RouteCheck{Status: offline.RouteUnsupported}, err
	}
	normTgt, err := offline.NormalizeLanguage(tgt)
	if err != nil {
		return offline.RouteCheck{Status: offline.RouteUnsupported}, err
	}
	if normSrc == normTgt {
		return offline.RouteCheck{Status: offline.RouteReady}, nil
	}
	pairs := offline.RequiredPairs(normSrc, normTgt)
	check := offline.RouteCheck{Pairs: pairs}
	for _, p := range pairs {
		if !f.readyPairs[p] {
			check.MissingPairs = append(check.MissingPairs, p)
		}
	}
	if len(check.MissingPairs) == 0 {
		check.Status = offline.RouteReady
		return check, nil
	}
	if len(f.supportedPairs) > 0 {
		for _, p := range pairs {
			if !f.supportedPairs[p] {
				check.Status = offline.RouteUnsupported
				return check, nil
			}
		}
	}
	check.Status = offline.RouteModelRequired
	return check, nil
}

func (f *fakeOfflineCatalog) Inventory() []offline.LanguageInfo {
	return f.inventory
}

type fakeOfflineRuntime struct {
	calls       int
	lastFrom    string
	lastTo      string
	lastTexts   []string
	translateFn func(ctx context.Context, from, to string, texts []string) ([]string, error)
}

func (f *fakeOfflineRuntime) TranslateBatch(ctx context.Context, from, to string, texts []string) ([]string, error) {
	f.calls++
	f.lastFrom = from
	f.lastTo = to
	f.lastTexts = append([]string(nil), texts...)
	if f.translateFn != nil {
		return f.translateFn(ctx, from, to, texts)
	}
	out := make([]string, len(texts))
	for i, text := range texts {
		if strings.TrimSpace(text) == "" {
			out[i] = text
			continue
		}
		out[i] = "[" + from + "->" + to + "] " + text
	}
	return out, nil
}

func TestOfflineProviderAvailabilityAndChineseIsolation(t *testing.T) {
	cat := &fakeOfflineCatalog{
		readyPairs: map[offline.PairKey]bool{
			{Source: "en", Target: "zh-Hans"}: true,
			{Source: "zh-Hans", Target: "en"}: true,
		},
		supportedPairs: map[offline.PairKey]bool{
			{Source: "en", Target: "zh-Hans"}: true,
			{Source: "zh-Hans", Target: "en"}: true,
			{Source: "en", Target: "zh-Hant"}: true,
			{Source: "zh-Hant", Target: "en"}: true,
		},
	}
	p := newOfflineProvider(OfflineID, cat, &fakeOfflineRuntime{})
	ctx := t.Context()

	if got := p.Availability(ctx, translation.LanguagePair{Source: "en", Target: "zh-Hans"}); got.Status != translation.Available {
		t.Fatalf("Availability(en->zh-Hans) = %+v, want Available", got)
	}
	// Traditional Chinese must never match Simplified Chinese models.
	for _, trad := range []translation.Language{"zh-Hant", "zh-TW", "zh-HK"} {
		if got := p.Availability(ctx, translation.LanguagePair{Source: "en", Target: trad}); got.Status != translation.ModelRequired {
			t.Fatalf("Availability(en->%s) = %+v, want ModelRequired", trad, got)
		}
		if got := p.Availability(ctx, translation.LanguagePair{Target: trad}); got.Status != translation.ModelRequired {
			t.Fatalf("Availability(auto->%s) = %+v, want ModelRequired", trad, got)
		}
	}
	if got := p.Availability(ctx, translation.LanguagePair{Target: "zh-Hans"}); got.Status != translation.Available {
		t.Fatalf("Availability(auto->zh-Hans) = %+v, want Available", got)
	}
	if got := p.Availability(ctx, translation.LanguagePair{Target: "en"}); got.Status != translation.Available {
		t.Fatalf("Availability(auto->en) = %+v, want Available", got)
	}
	if got := p.Availability(ctx, translation.LanguagePair{Source: "en", Target: "xx"}); got.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("Availability(en->xx) = %+v, want UnsupportedLanguagePair", got)
	}
	if got := newOfflineProvider(OfflineID, nil, nil).Availability(ctx, translation.LanguagePair{Target: "en"}); got.Status != translation.Unavailable {
		t.Fatalf("unconfigured Availability = %+v, want Unavailable", got)
	}
}

func TestOfflineProviderTranslatePlainHTMLAndAutoDetect(t *testing.T) {
	cat := &fakeOfflineCatalog{
		readyPairs: map[offline.PairKey]bool{
			{Source: "en", Target: "zh-Hans"}: true,
			{Source: "zh-Hans", Target: "en"}: true,
			{Source: "ja", Target: "en"}:      true,
		},
		inventory: []offline.LanguageInfo{
			{Language: "zh-Hans", Status: offline.ModelReady},
			{Language: "ja", Status: offline.ModelReady},
		},
	}
	rt := &fakeOfflineRuntime{}
	p := newOfflineProvider(OfflineID, cat, rt)

	// Plain auto-detect Japanese -> zh-Hans pivot route.
	res, err := p.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Target: "zh-Hans"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "明日の朝、駅で会えますか？"}},
	})
	if err != nil {
		t.Fatalf("Translate(ja->zh-Hans) error: %v", err)
	}
	if res.Languages.Source != "ja" || res.Segments[0].Text != "[ja->zh-Hans] 明日の朝、駅で会えますか？" {
		t.Fatalf("unexpected plain result: %+v", res)
	}

	// HTML keeps markup intact and translates only text nodes.
	htmlRes, err := p.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "zh-Hans"},
		Format:    translation.TextHTML,
		Segments:  []translation.Segment{{Text: "<p>Hello <b>world</b></p>"}},
	})
	if err != nil {
		t.Fatalf("Translate(HTML) error: %v", err)
	}
	if htmlRes.Segments[0].Text != "<p>[en-&gt;zh-Hans] Hello <b>[en-&gt;zh-Hans] world</b></p>" {
		t.Fatalf("HTML result lost markup or translation: %q", htmlRes.Segments[0].Text)
	}

	// Same-language CheckConnection ("Hello" -> en) echoes without calling runtime.
	callsBefore := rt.calls
	if err := CheckConnection(t.Context(), p, translation.LanguagePair{Target: "en"}); err != nil {
		t.Fatalf("CheckConnection(en) error: %v", err)
	}
	if rt.calls != callsBefore {
		t.Fatalf("same-language CheckConnection invoked runtime")
	}
}

func TestOfflineProviderStrictErrorsNoFallback(t *testing.T) {
	cat := &fakeOfflineCatalog{
		readyPairs: map[offline.PairKey]bool{
			{Source: "en", Target: "zh-Hans"}: true,
		},
		supportedPairs: map[offline.PairKey]bool{
			{Source: "en", Target: "zh-Hans"}: true,
			{Source: "zh-Hant", Target: "en"}: true,
		},
	}
	rt := &fakeOfflineRuntime{}
	p := newOfflineProvider(OfflineID, cat, rt)

	// Ambiguous Chinese must fail explicitly instead of guessing zh-Hans.
	_, err := p.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "明天早上去工作"}},
	})
	requireError(t, err, translation.ErrorUnsupportedLanguage)
	if rt.calls != 0 {
		t.Fatalf("ambiguous Chinese invoked runtime")
	}

	// Missing model on detected source returns ErrorModelRequired with the missing language without calling runtime.
	_, err = p.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "我們明天早上可以在車站見面嗎？"}},
	})
	missingErr := requireError(t, err, translation.ErrorModelRequired)
	if missingErr.Language != "zh-Hant" {
		t.Fatalf("missingErr.Language = %q, want zh-Hant", missingErr.Language)
	}
	if rt.calls != 0 {
		t.Fatalf("missing model invoked runtime")
	}

	// Non-prose slash command and English bot usage text do not fail with missing French model.
	for _, msg := range []string{
		"/issue",
		"Usage:\n/issue A short title\n/issue A short title (newline) description\n/issue \"A title\" \"A description\"",
	} {
		res, err := p.Translate(t.Context(), translation.Request{
			Languages: translation.LanguagePair{Target: "en"},
			Format:    translation.TextPlain,
			Segments:  []translation.Segment{{Text: msg}},
		})
		if err != nil {
			t.Fatalf("Translate(%q) error = %v", msg, err)
		}
		if len(res.Segments) != 1 || res.Segments[0].Text != msg {
			t.Fatalf("Translate(%q) = %+v, want echoed original", msg, res)
		}
	}
	if rt.calls != 0 {
		t.Fatalf("slash command / same-language English invoked runtime")
	}

	// Inference failure returns ErrorUnavailable cleanly.
	failRT := &fakeOfflineRuntime{
		translateFn: func(context.Context, string, string, []string) ([]string, error) {
			return nil, errors.New("boom")
		},
	}
	failProvider := newOfflineProvider(OfflineID, cat, failRT)
	_, err = failProvider.Translate(t.Context(), translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "zh-Hans"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	requireError(t, err, translation.ErrorUnavailable)

	// Context cancellation surfaces context.Canceled directly.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = p.Translate(ctx, translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "zh-Hans"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Translate err = %v, want context.Canceled", err)
	}
}

func TestServiceReloadKeepsSharedOfflineRuntimeAlive(t *testing.T) {
	modelsDir := t.TempDir()
	rt := offline.NewRuntime(offline.RuntimeConfig{ModelsDir: modelsDir})
	defer rt.Close()
	cat := offline.NewCatalog(offline.CatalogConfig{Root: modelsDir})

	// Closing a Service built with shared offline dependencies must not close the shared Runtime,
	// and offline requests must never touch the network client.
	noNetClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("offline provider must never make HTTP request: %s", r.URL)
		return nil, errors.New("unexpected network call")
	})}
	prefs := config.TranslationPrefs{DefaultProvider: OfflineID}

	svc1, err := NewServiceWithOptions(prefs, nil, noNetClient, ServiceOptions{
		OfflineCatalog: cat,
		OfflineRuntime: rt,
	})
	if err != nil {
		t.Fatalf("first NewServiceWithOptions: %v", err)
	}
	svc1.Close()

	svc2, err := NewServiceWithOptions(prefs, nil, noNetClient, ServiceOptions{
		OfflineCatalog: cat,
		OfflineRuntime: rt,
	})
	if err != nil {
		t.Fatalf("second NewServiceWithOptions: %v", err)
	}
	defer svc2.Close()

	// Missing model returns ErrorModelRequired (not ErrRuntimeClosed or online fallback).
	_, err = svc2.TranslateText(t.Context(), OfflineID, translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "ja"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	requireError(t, err, translation.ErrorModelRequired)

	// Same-language translation succeeds across reloaded Service.
	res, err := svc2.TranslateText(t.Context(), OfflineID, translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	if err != nil || res.Segments[0].Text != "Hello" {
		t.Fatalf("same-language TranslateText after reload = %+v, %v", res, err)
	}

	// Without offline dependencies configured, OfflineID is unavailable.
	svcNoOffline, err := NewService(prefs, nil, noNetClient)
	if err != nil {
		t.Fatalf("NewService without offline: %v", err)
	}
	defer svcNoOffline.Close()
	_, err = svcNoOffline.TranslateText(t.Context(), OfflineID, translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	requireError(t, err, translation.ErrorUnavailable)
}
