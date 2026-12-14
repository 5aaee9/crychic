// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/language"

	"crychic/internal/translation"
)

type appleLocalePair struct {
	Source string
	Target string
}

type appleTextResult struct {
	TargetText   string
	SourceLocale string
}

type appleBackend interface {
	Available() error
	SupportedPairs(ctx context.Context) ([]appleLocalePair, error)
	DetectLanguage(text string) string
	TranslateString(ctx context.Context, text, sourceLocale, targetLocale string) (appleTextResult, error)
}

var appleDefaultLocales = map[string]string{
	"ar": "ar_AE",
	"de": "de_DE",
	"en": "en_US",
	"es": "es_ES",
	"fr": "fr_FR",
	"hi": "hi_IN",
	"id": "id_ID",
	"it": "it_IT",
	"ja": "ja_JP",
	"ko": "ko_KR",
	"nl": "nl_NL",
	"pl": "pl_PL",
	"pt": "pt_BR",
	"ru": "ru_RU",
	"th": "th_TH",
	"tr": "tr_TR",
	"uk": "uk_UA",
	"vi": "vi_VN",
}

type appleProvider struct {
	id      string
	backend appleBackend

	pairsMu       sync.RWMutex
	cachedPairs   []appleLocalePair
	cachedLocales []string
}

func newAppleTranslate(id string, backend appleBackend) *appleProvider {
	if id == "" {
		id = AppleTranslateID
	}
	return &appleProvider{id: id, backend: backend}
}

func (provider *appleProvider) ID() string { return provider.id }

func (provider *appleProvider) Availability(ctx context.Context, pair translation.LanguagePair) translation.Availability {
	if err := ctx.Err(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	if err := provider.backendAvailable(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	pairs, locales, err := provider.supportedPairs(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return translation.Availability{Status: translation.Unavailable, Err: err}
		}
		pairs, locales = nil, nil
	}
	source, target, err := resolveApplePair(pair, locales, pairs, provider.id)
	if err != nil {
		return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
	}
	_ = source
	_ = target
	return translation.Availability{Status: translation.Available}
}

func (provider *appleProvider) Translate(ctx context.Context, request translation.Request) (translation.Result, error) {
	if err := request.Validate(); err != nil {
		return translation.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return translation.Result{}, err
	}
	if request.Format == translation.TextHTML {
		return translation.TranslateHTML(ctx, provider.id, request, provider.Translate)
	}
	if request.Context != "" {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorInvalidRequest,
			ProviderID: provider.id,
			Err:        errors.New("provider does not accept surrounding context"),
		}
	}
	if err := provider.backendAvailable(); err != nil {
		return translation.Result{}, err
	}

	pairs, locales, err := provider.supportedPairs(ctx)
	if err != nil && ctx.Err() != nil {
		return translation.Result{}, ctx.Err()
	}
	sourceLocale, targetLocale, err := resolveApplePair(request.Languages, locales, pairs, provider.id)
	if err != nil {
		return translation.Result{}, err
	}

	nonEmpty := make([]string, 0, len(request.Segments))
	for _, segment := range request.Segments {
		if strings.TrimSpace(segment.Text) != "" {
			nonEmpty = append(nonEmpty, segment.Text)
		}
	}
	if len(nonEmpty) == 0 {
		segments := make([]translation.TranslatedSegment, len(request.Segments))
		for i, segment := range request.Segments {
			segments[i] = translation.TranslatedSegment{Text: segment.Text}
		}
		return translation.Result{
			Languages: translation.LanguagePair{Source: request.Languages.Source, Target: request.Languages.Target},
			Segments:  segments,
		}, nil
	}

	// Detect source language over the entire message when auto-detecting so
	// multi-segment HTML messages share one consistent source locale.
	if sourceLocale == "" {
		if detectedRaw := strings.TrimSpace(provider.backend.DetectLanguage(strings.Join(nonEmpty, "\n"))); detectedRaw != "" {
			resolvedDetected, ok := resolveAppleLocale(translation.Language(detectedRaw), locales)
			if !ok {
				return translation.Result{}, &translation.Error{
					Kind:       translation.ErrorUnsupportedLanguage,
					ProviderID: provider.id,
					Err:        errors.New("source language is not supported by Apple Translate"),
				}
			}
			if sameAppleLocaleVariant(resolvedDetected, targetLocale) {
				detected := appleDetectedLanguage(resolvedDetected)
				segments := make([]translation.TranslatedSegment, len(request.Segments))
				for i, segment := range request.Segments {
					segments[i] = translation.TranslatedSegment{
						Text:           segment.Text,
						SourceLanguage: detected,
					}
				}
				return translation.Result{
					Languages: translation.LanguagePair{
						Source: translation.CommonSource(segments),
						Target: request.Languages.Target,
					},
					Segments: segments,
				}, nil
			}
			if appleLocaleBase(resolvedDetected) == appleLocaleBase(targetLocale) {
				// Reject cross-variant pairs such as zh-Hans <-> zh-Hant or en-US <-> en-GB.
				return translation.Result{}, &translation.Error{
					Kind:       translation.ErrorUnsupportedLanguage,
					ProviderID: provider.id,
					Err:        errors.New("source and target language variant pair is not supported"),
				}
			}
			if len(pairs) > 0 && !containsApplePair(pairs, resolvedDetected, targetLocale) {
				return translation.Result{}, &translation.Error{
					Kind:       translation.ErrorUnsupportedLanguage,
					ProviderID: provider.id,
					Err:        errors.New("language pair is not supported by Apple Translate"),
				}
			}
			sourceLocale = resolvedDetected
		}
	}

	segments := make([]translation.TranslatedSegment, len(request.Segments))
	detectedLocale := sourceLocale
	for i, segment := range request.Segments {
		if strings.TrimSpace(segment.Text) == "" {
			segments[i] = translation.TranslatedSegment{Text: segment.Text}
			continue
		}
		res, err := provider.backend.TranslateString(ctx, segment.Text, sourceLocale, targetLocale)
		if err != nil {
			if ctx.Err() != nil {
				return translation.Result{}, ctx.Err()
			}
			return translation.Result{}, provider.wrapBackendError(err)
		}
		if res.SourceLocale != "" {
			if sourceLocale == "" {
				sourceLocale = res.SourceLocale
			}
			if detectedLocale == "" {
				detectedLocale = res.SourceLocale
			}
		}
		segments[i] = translation.TranslatedSegment{
			Text:           res.TargetText,
			SourceLanguage: appleDetectedLanguage(res.SourceLocale),
		}
	}

	detected := appleDetectedLanguage(detectedLocale)
	if detected != "" {
		for i := range segments {
			if segments[i].SourceLanguage == "" {
				segments[i].SourceLanguage = detected
			}
		}
	}
	return translation.Result{
		Languages: translation.LanguagePair{
			Source: translation.CommonSource(segments),
			Target: request.Languages.Target,
		},
		Segments: segments,
	}, nil
}

func (provider *appleProvider) backendAvailable() error {
	if provider.backend == nil {
		return &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: provider.id,
			Err:        errors.New("Apple Translate is unavailable"),
		}
	}
	if err := provider.backend.Available(); err != nil {
		return provider.wrapBackendError(err)
	}
	return nil
}

func (provider *appleProvider) supportedPairs(ctx context.Context) ([]appleLocalePair, []string, error) {
	provider.pairsMu.RLock()
	if len(provider.cachedPairs) > 0 {
		pairs := provider.cachedPairs
		locales := provider.cachedLocales
		provider.pairsMu.RUnlock()
		return pairs, locales, nil
	}
	provider.pairsMu.RUnlock()

	pairs, err := provider.backend.SupportedPairs(ctx)
	if err != nil || len(pairs) == 0 {
		return nil, nil, err
	}
	seen := make(map[string]struct{}, len(pairs)*2)
	locales := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		if pair.Source != "" {
			if _, ok := seen[pair.Source]; !ok {
				seen[pair.Source] = struct{}{}
				locales = append(locales, pair.Source)
			}
		}
		if pair.Target != "" {
			if _, ok := seen[pair.Target]; !ok {
				seen[pair.Target] = struct{}{}
				locales = append(locales, pair.Target)
			}
		}
	}
	slices.Sort(locales)

	provider.pairsMu.Lock()
	provider.cachedPairs = pairs
	provider.cachedLocales = locales
	provider.pairsMu.Unlock()
	return pairs, locales, nil
}

func (provider *appleProvider) wrapBackendError(err error) error {
	var failure *translation.Error
	if errors.As(err, &failure) {
		if failure.ProviderID == "" {
			cloned := *failure
			cloned.ProviderID = provider.id
			return &cloned
		}
		return failure
	}
	return &translation.Error{
		Kind:       translation.ErrorUnavailable,
		ProviderID: provider.id,
		Err:        err,
	}
}

func resolveApplePair(pair translation.LanguagePair, supportedLocales []string, supportedPairs []appleLocalePair, providerID string) (string, string, error) {
	if pair.Target == "" {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
		}
	}
	target, ok := resolveAppleLocale(pair.Target, supportedLocales)
	if !ok {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
		}
	}
	if pair.Source == "" {
		return "", target, nil
	}
	source, ok := resolveAppleLocale(pair.Source, supportedLocales)
	if !ok {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
		}
	}
	// Apple Translation rejects same-language pairs, including zh-Hans <-> zh-Hant and en-US <-> en-GB.
	if appleLocaleBase(source) == appleLocaleBase(target) {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
			Err:        errors.New("source and target languages must differ"),
		}
	}
	if len(supportedPairs) > 0 && !containsApplePair(supportedPairs, source, target) {
		return "", "", &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: providerID,
			Err:        errors.New("language pair is not supported by Apple Translate"),
		}
	}
	return source, target, nil
}

func resolveAppleLocale(value translation.Language, supportedLocales []string) (string, bool) {
	raw := strings.TrimSpace(string(value))
	if raw == "" {
		return "", false
	}
	tag, err := language.Parse(strings.ReplaceAll(raw, "_", "-"))
	if err != nil || tag == language.Und {
		return "", false
	}
	base, _ := tag.Base()
	baseCode := base.String()
	if baseCode == "zh" {
		script, _ := tag.Script()
		candidate := "zh_CN"
		if script.String() == "Hant" {
			candidate = "zh_TW"
		}
		if len(supportedLocales) == 0 {
			return candidate, true
		}
		if slices.Contains(supportedLocales, candidate) {
			return candidate, true
		}
		return "", false
	}

	region, regionConf := tag.Region()
	if len(supportedLocales) > 0 {
		if regionConf == language.Exact {
			exact := baseCode + "_" + region.String()
			if slices.Contains(supportedLocales, exact) {
				return exact, true
			}
		}
		if preferred, ok := appleDefaultLocales[baseCode]; ok && slices.Contains(supportedLocales, preferred) {
			return preferred, true
		}
		upper := baseCode + "_" + strings.ToUpper(baseCode)
		if slices.Contains(supportedLocales, upper) {
			return upper, true
		}
		for _, candidate := range supportedLocales {
			if appleLocaleBase(candidate) == baseCode {
				return candidate, true
			}
		}
		return "", false
	}

	if regionConf == language.Exact {
		switch baseCode {
		case "en":
			if region.String() == "GB" {
				return "en_GB", true
			}
			if region.String() == "US" {
				return "en_US", true
			}
		case "pt":
			if region.String() == "PT" {
				return "pt_PT", true
			}
			if region.String() == "BR" {
				return "pt_BR", true
			}
		}
	}
	if fallback, ok := appleDefaultLocales[baseCode]; ok {
		return fallback, true
	}
	return "", false
}

func appleLocaleBase(locale string) string {
	base, _, _ := strings.Cut(strings.ReplaceAll(locale, "-", "_"), "_")
	return strings.ToLower(base)
}

func sameAppleLocaleVariant(source, target string) bool {
	if source == target {
		return true
	}
	// Traditional and Simplified Chinese are distinct scripts and must not match.
	if appleLocaleBase(source) == "zh" || appleLocaleBase(target) == "zh" {
		return false
	}
	return appleLocaleBase(source) == appleLocaleBase(target)
}

func containsApplePair(pairs []appleLocalePair, source, target string) bool {
	for _, pair := range pairs {
		if pair.Source == source && pair.Target == target {
			return true
		}
	}
	return false
}

func appleDetectedLanguage(locale string) translation.Language {
	if strings.TrimSpace(locale) == "" {
		return ""
	}
	return detectedLanguage(strings.ReplaceAll(locale, "_", "-"))
}

func classifyAppleNSError(domain string, code int64, message, providerID string) error {
	message = strings.TrimSpace(message)
	if message == "" {
		message = "Apple Translate failed"
	}
	kind := translation.ErrorResponse
	switch domain {
	case "TranslationErrorDomain":
		switch code {
		case 2, 3, 11, 14:
			kind = translation.ErrorUnsupportedLanguage
		case 7, 8:
			kind = translation.ErrorTemporary
		case 16:
			kind = translation.ErrorModelRequired
		}
	case "CrychicAppleTranslate":
		kind = translation.ErrorUnsupportedLanguage
	case "NSURLErrorDomain":
		kind = translation.ErrorTemporary
	}
	return &translation.Error{
		Kind:       kind,
		ProviderID: providerID,
		Err:        errors.New(message),
	}
}

func parseMacOSMajor(version string) int {
	version = strings.TrimSpace(strings.ReplaceAll(version, "\x00", ""))
	if version == "" {
		return 0
	}
	majorText, _, _ := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if err != nil || major < 0 {
		return 0
	}
	return major
}
