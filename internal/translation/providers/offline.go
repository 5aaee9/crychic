// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"errors"
	"strings"

	"crychic/internal/translation"
	"crychic/internal/translation/offline"
)

type offlineCatalog interface {
	CheckRoute(src, tgt string) (offline.RouteCheck, error)
	Inventory() []offline.LanguageInfo
}

type offlineRuntime interface {
	TranslateBatch(ctx context.Context, from, to string, texts []string) ([]string, error)
}

type offlineProvider struct {
	id      string
	catalog offlineCatalog
	runtime offlineRuntime
}

// NewOffline creates a translation provider backed by local Bergamot models.
// It never downloads models during translation and never falls back to online providers.
func NewOffline(catalog *offline.Catalog, runtime *offline.Runtime) translation.Provider {
	return newOfflineProvider(OfflineID, catalog, runtime)
}

func newOfflineProvider(id string, catalog offlineCatalog, runtime offlineRuntime) *offlineProvider {
	if id == "" {
		id = OfflineID
	}
	return &offlineProvider{
		id:      id,
		catalog: catalog,
		runtime: runtime,
	}
}

func (p *offlineProvider) ID() string { return p.id }

func (p *offlineProvider) Availability(ctx context.Context, pair translation.LanguagePair) translation.Availability {
	if err := ctx.Err(); err != nil {
		return translation.Availability{Status: translation.Unavailable, Err: err}
	}
	if p.catalog == nil || p.runtime == nil {
		return translation.Availability{Status: translation.Unavailable, Err: errors.New("offline translation is not configured")}
	}
	tgt, err := offline.NormalizeLanguage(string(pair.Target))
	if err != nil {
		return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
	}
	if pair.Source != "" {
		src, err := offline.NormalizeLanguage(string(pair.Source))
		if err != nil {
			return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
		}
		return p.routeAvailability(src, tgt)
	}
	if tgt == offline.PivotLanguage {
		return translation.Availability{Status: translation.Available}
	}
	// Auto-detecting into any non-English target always requires en -> target.
	return p.routeAvailability(offline.PivotLanguage, tgt)
}

func (p *offlineProvider) routeAvailability(src, tgt string) translation.Availability {
	check, err := p.catalog.CheckRoute(src, tgt)
	if err != nil {
		return translation.Availability{Status: translation.UnsupportedLanguagePair, Err: err}
	}
	switch check.Status {
	case offline.RouteReady:
		return translation.Availability{Status: translation.Available}
	case offline.RouteUnsupported:
		return translation.Availability{Status: translation.UnsupportedLanguagePair}
	default:
		return translation.Availability{
			Status:   translation.ModelRequired,
			Language: translation.Language(missingOfflineLanguage(check, src, tgt)),
		}
	}
}

func missingOfflineLanguage(check offline.RouteCheck, src, tgt string) string {
	for _, pairs := range [][]offline.PairKey{check.MissingPairs, check.DamagedPairs} {
		for _, pair := range pairs {
			if pair.Source != "" && pair.Source != offline.PivotLanguage {
				return pair.Source
			}
			if pair.Target != "" && pair.Target != offline.PivotLanguage {
				return pair.Target
			}
		}
	}
	if src != "" && src != offline.PivotLanguage {
		return src
	}
	if tgt != "" && tgt != offline.PivotLanguage {
		return tgt
	}
	return ""
}

func (p *offlineProvider) Translate(ctx context.Context, request translation.Request) (translation.Result, error) {
	if err := request.Validate(); err != nil {
		return translation.Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return translation.Result{}, err
	}
	if request.Format == translation.TextHTML {
		return translation.TranslateHTML(ctx, p.id, request, p.Translate)
	}
	if request.Context != "" {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorInvalidRequest,
			ProviderID: p.id,
			Err:        errors.New("provider does not accept surrounding context"),
		}
	}
	if p.catalog == nil || p.runtime == nil {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: p.id,
			Err:        errors.New("offline translation is not configured"),
		}
	}

	tgt, err := offline.NormalizeLanguage(string(request.Languages.Target))
	if err != nil {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorUnsupportedLanguage,
			ProviderID: p.id,
			Err:        err,
		}
	}

	nonEmpty := make([]string, 0, len(request.Segments))
	for _, seg := range request.Segments {
		if strings.TrimSpace(seg.Text) != "" {
			nonEmpty = append(nonEmpty, seg.Text)
		}
	}
	if len(nonEmpty) == 0 {
		segments := make([]translation.TranslatedSegment, len(request.Segments))
		for i, seg := range request.Segments {
			segments[i] = translation.TranslatedSegment{Text: seg.Text}
		}
		return translation.Result{
			Languages: request.Languages,
			Segments:  segments,
		}, nil
	}

	var src string
	if request.Languages.Source != "" {
		src, err = offline.NormalizeLanguage(string(request.Languages.Source))
		if err != nil {
			return translation.Result{}, &translation.Error{
				Kind:       translation.ErrorUnsupportedLanguage,
				ProviderID: p.id,
				Err:        err,
			}
		}
	} else {
		var installed []string
		for _, info := range p.catalog.Inventory() {
			if info.Status == offline.ModelReady {
				installed = append(installed, info.Language)
			}
		}
		joined := strings.Join(nonEmpty, "\n")
		detected, detectErr := offline.DetectLanguage(joined, installed...)
		if detectErr != nil {
			if errors.Is(detectErr, offline.ErrUndetectedLanguage) && offline.HasNoProse(joined) {
				segments := make([]translation.TranslatedSegment, len(request.Segments))
				for i, seg := range request.Segments {
					segments[i] = translation.TranslatedSegment{Text: seg.Text}
				}
				return translation.Result{
					Languages: request.Languages,
					Segments:  segments,
				}, nil
			}
			return translation.Result{}, &translation.Error{
				Kind:       translation.ErrorUnsupportedLanguage,
				ProviderID: p.id,
				Err:        detectErr,
			}
		}
		src = detected
	}

	srcLang := translation.Language(src)
	if src == tgt {
		segments := make([]translation.TranslatedSegment, len(request.Segments))
		for i, seg := range request.Segments {
			segments[i] = translation.TranslatedSegment{Text: seg.Text, SourceLanguage: srcLang}
		}
		return translation.Result{
			Languages: translation.LanguagePair{Source: srcLang, Target: request.Languages.Target},
			Segments:  segments,
		}, nil
	}

	if avail := p.routeAvailability(src, tgt); avail.Status != translation.Available {
		return translation.Result{}, avail.ErrorFor(p.id)
	}

	texts := make([]string, len(request.Segments))
	for i, seg := range request.Segments {
		texts[i] = seg.Text
	}
	translated, err := p.runtime.TranslateBatch(ctx, src, tgt, texts)
	if err != nil {
		if ctx.Err() != nil {
			return translation.Result{}, ctx.Err()
		}
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorUnavailable,
			ProviderID: p.id,
			Err:        err,
		}
	}
	if len(translated) != len(request.Segments) {
		return translation.Result{}, &translation.Error{
			Kind:       translation.ErrorResponse,
			ProviderID: p.id,
			Err:        errors.New("offline translation returned unexpected segment count"),
		}
	}

	segments := make([]translation.TranslatedSegment, len(translated))
	for i, text := range translated {
		segments[i] = translation.TranslatedSegment{
			Text:           text,
			SourceLanguage: srcLang,
		}
	}
	return translation.Result{
		Languages: translation.LanguagePair{
			Source: srcLang,
			Target: request.Languages.Target,
		},
		Segments: segments,
	}, nil
}
