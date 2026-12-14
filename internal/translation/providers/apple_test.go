// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"crychic/internal/config"
	"crychic/internal/translation"
)

type fakeAppleBackend struct {
	availableErr error
	pairs        []appleLocalePair
	pairsErr     error
	pairsCalls   atomic.Int32
	detectFn     func(text string) string
	translateFn  func(ctx context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error)
	mu           sync.Mutex
	seenCalls    []fakeAppleCall
}

type fakeAppleCall struct {
	text   string
	source string
	target string
}

func (f *fakeAppleBackend) Available() error { return f.availableErr }

func (f *fakeAppleBackend) SupportedPairs(ctx context.Context) ([]appleLocalePair, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.pairsCalls.Add(1)
	return f.pairs, f.pairsErr
}

func (f *fakeAppleBackend) DetectLanguage(text string) string {
	if f.detectFn != nil {
		return f.detectFn(text)
	}
	return ""
}

func (f *fakeAppleBackend) TranslateString(ctx context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error) {
	f.mu.Lock()
	f.seenCalls = append(f.seenCalls, fakeAppleCall{text: text, source: sourceLocale, target: targetLocale})
	f.mu.Unlock()
	if f.translateFn != nil {
		return f.translateFn(ctx, text, sourceLocale, targetLocale)
	}
	return appleTextResult{
		TargetText:   "[" + targetLocale + "] " + text,
		SourceLocale: sourceLocale,
	}, nil
}

func defaultFakePairs() []appleLocalePair {
	return []appleLocalePair{
		{Source: "en_US", Target: "zh_CN"},
		{Source: "en_US", Target: "zh_TW"},
		{Source: "en_US", Target: "fr_FR"},
		{Source: "en_US", Target: "ja_JP"},
		{Source: "zh_CN", Target: "en_US"},
		{Source: "zh_TW", Target: "en_US"},
		{Source: "fr_FR", Target: "en_US"},
		{Source: "ja_JP", Target: "en_US"},
		{Source: "en_GB", Target: "fr_FR"},
	}
}

func TestAppleTranslateLanguageMappingAndAvailability(t *testing.T) {
	backend := &fakeAppleBackend{pairs: defaultFakePairs()}
	provider := newAppleTranslate(AppleTranslateID, backend)

	if avail := provider.Availability(context.Background(), translation.LanguagePair{Source: "en", Target: "zh-Hans"}); avail.Status != translation.Available {
		t.Fatalf("en -> zh-Hans availability = %+v, want Available", avail)
	}
	if avail := provider.Availability(context.Background(), translation.LanguagePair{Source: "en", Target: "zh-TW"}); avail.Status != translation.Available {
		t.Fatalf("en -> zh-TW availability = %+v, want Available", avail)
	}
	if avail := provider.Availability(context.Background(), translation.LanguagePair{Source: "en", Target: "zh-HK"}); avail.Status != translation.Available {
		t.Fatalf("en -> zh-HK availability = %+v, want Available", avail)
	}
	if avail := provider.Availability(context.Background(), translation.LanguagePair{Source: "zh-Hans", Target: "zh-Hant"}); avail.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("zh-Hans -> zh-Hant availability = %+v, want UnsupportedLanguagePair", avail)
	}
	if avail := provider.Availability(context.Background(), translation.LanguagePair{Source: "en-US", Target: "en-GB"}); avail.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("en-US -> en-GB availability = %+v, want UnsupportedLanguagePair", avail)
	}
	if avail := provider.Availability(context.Background(), translation.LanguagePair{Target: "sv"}); avail.Status != translation.UnsupportedLanguagePair {
		t.Fatalf("auto -> sv availability = %+v, want UnsupportedLanguagePair", avail)
	}
	if got := backend.pairsCalls.Load(); got != 1 {
		t.Fatalf("SupportedPairs calls = %d, want 1 (cached)", got)
	}
}

func TestAppleTranslatePlainAndHTMLBatch(t *testing.T) {
	backend := &fakeAppleBackend{
		pairs: defaultFakePairs(),
		detectFn: func(text string) string {
			if strings.Contains(text, "Hello") {
				return "en"
			}
			return ""
		},
		translateFn: func(_ context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error) {
			return appleTextResult{
				TargetText:   "T(" + sourceLocale + "->" + targetLocale + "):" + text,
				SourceLocale: sourceLocale,
			}, nil
		},
	}
	provider := newAppleTranslate(AppleTranslateID, backend)

	plain, err := provider.Translate(context.Background(), translation.Request{
		Languages: translation.LanguagePair{Target: "zh-Hans"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}, {Text: "world"}},
	})
	if err != nil {
		t.Fatalf("plain Translate failed: %v", err)
	}
	if plain.Languages.Source != "en-US" {
		t.Fatalf("detected source = %q, want en-US", plain.Languages.Source)
	}
	if plain.Segments[0].Text != "T(en_US->zh_CN):Hello" || plain.Segments[1].Text != "T(en_US->zh_CN):world" {
		t.Fatalf("segments = %+v", plain.Segments)
	}

	htmlRes, err := provider.Translate(context.Background(), translation.Request{
		Languages: translation.LanguagePair{Source: "en-GB", Target: "fr"},
		Format:    translation.TextHTML,
		Segments:  []translation.Segment{{Text: "<p>Hello <code>keep()</code> world</p>"}},
	})
	if err != nil {
		t.Fatalf("HTML Translate failed: %v", err)
	}
	got := htmlRes.Segments[0].Text
	if !strings.Contains(got, "<code>keep()</code>") || !strings.Contains(got, "T(en_GB-&gt;fr_FR):") {
		t.Fatalf("HTML output = %q", got)
	}
}

func TestAppleTranslateAutoDetectFallbackAndSameLanguage(t *testing.T) {
	backend := &fakeAppleBackend{
		pairs: defaultFakePairs(),
		detectFn: func(text string) string {
			switch text {
			case "Hello":
				return "en"
			case "你好":
				return "zh-Hans"
			case "Hej":
				return "sv"
			default:
				return ""
			}
		},
		translateFn: func(_ context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error) {
			return appleTextResult{
				TargetText:   "translated:" + text,
				SourceLocale: "ja_JP",
			}, nil
		},
	}
	provider := newAppleTranslate(AppleTranslateID, backend)

	// Same-language auto-detect (e.g. CheckConnection with target=en) echoes cleanly.
	if err := CheckConnection(context.Background(), provider, translation.LanguagePair{Target: "en"}); err != nil {
		t.Fatalf("CheckConnection(target=en) = %v, want nil", err)
	}

	// Simplified -> Traditional Chinese must still return UnsupportedLanguage, never echo or silently swap.
	_, err := provider.Translate(context.Background(), translation.Request{
		Languages: translation.LanguagePair{Target: "zh-Hant"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "你好"}},
	})
	var failure *translation.Error
	if !errors.As(err, &failure) || failure.Kind != translation.ErrorUnsupportedLanguage {
		t.Fatalf("zh-Hans -> zh-Hant error = %v, want ErrorUnsupportedLanguage", err)
	}

	// Unsupported detected language returns ErrorUnsupportedLanguage.
	_, err = provider.Translate(context.Background(), translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hej"}},
	})
	if !errors.As(err, &failure) || failure.Kind != translation.ErrorUnsupportedLanguage {
		t.Fatalf("sv -> en error = %v, want ErrorUnsupportedLanguage", err)
	}

	// When DetectLanguage returns empty, pass nil/empty source to _LTTextSession and reuse returned source locale.
	res, err := provider.Translate(context.Background(), translation.Request{
		Languages: translation.LanguagePair{Target: "en"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "a"}, {Text: "b"}},
	})
	if err != nil {
		t.Fatalf("fallback Translate failed: %v", err)
	}
	if res.Languages.Source != "ja-JP" {
		t.Fatalf("source = %q, want ja-JP", res.Languages.Source)
	}
	if len(backend.seenCalls) != 2 || backend.seenCalls[0].source != "" || backend.seenCalls[1].source != "ja_JP" {
		t.Fatalf("seen calls = %+v", backend.seenCalls)
	}
}

func TestAppleTranslateCancellationAndErrorClassification(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	backend := &fakeAppleBackend{
		pairs: defaultFakePairs(),
		translateFn: func(ctx context.Context, _, _, _ string) (appleTextResult, error) {
			cancel()
			<-ctx.Done()
			return appleTextResult{}, ctx.Err()
		},
	}
	provider := newAppleTranslate(AppleTranslateID, backend)

	_, err := provider.Translate(ctx, translation.Request{
		Languages: translation.LanguagePair{Source: "en", Target: "fr"},
		Format:    translation.TextPlain,
		Segments:  []translation.Segment{{Text: "Hello"}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled error = %v, want context.Canceled", err)
	}

	cases := []struct {
		domain string
		code   int64
		want   translation.ErrorKind
	}{
		{"TranslationErrorDomain", 11, translation.ErrorUnsupportedLanguage},
		{"TranslationErrorDomain", 16, translation.ErrorModelRequired},
		{"TranslationErrorDomain", 7, translation.ErrorTemporary},
		{"NSURLErrorDomain", -1009, translation.ErrorTemporary},
		{"CrychicAppleTranslate", 1, translation.ErrorUnsupportedLanguage},
	}
	for _, tc := range cases {
		err := classifyAppleNSError(tc.domain, tc.code, "msg", AppleTranslateID)
		var failure *translation.Error
		if !errors.As(err, &failure) || failure.Kind != tc.want {
			t.Fatalf("classify(%s,%d) = %v, want %v", tc.domain, tc.code, err, tc.want)
		}
	}
}

func TestAppleTranslateUnavailablePlatformAndParsing(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if AppleTranslateAvailable() {
			t.Fatal("AppleTranslateAvailable() = true on non-darwin")
		}
		_, err := NewConfigured(config.TranslationProviderPrefs{ID: AppleTranslateID, Kind: AppleTranslateID}, nil, nil, nil)
		var failure *translation.Error
		if !errors.As(err, &failure) || failure.Kind != translation.ErrorUnavailable {
			t.Fatalf("non-darwin NewConfigured error = %v, want ErrorUnavailable", err)
		}
	}
	if got := appleDetectedLanguage("zh_CN"); got != "zh-Hans" {
		t.Fatalf("appleDetectedLanguage(zh_CN) = %q, want zh-Hans", got)
	}
	if got := appleDetectedLanguage("zh_TW"); got != "zh-Hant" {
		t.Fatalf("appleDetectedLanguage(zh_TW) = %q, want zh-Hant", got)
	}
	if got := parseMacOSMajor("26.5.1\x00"); got != 26 {
		t.Fatalf("parseMacOSMajor = %d, want 26", got)
	}
}
