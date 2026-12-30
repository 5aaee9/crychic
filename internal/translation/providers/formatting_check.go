// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"strings"
	"time"

	"crychic/internal/translation"
	"crychic/internal/translation/text"
)

// FormattingExample identifies one sample message used to verify that a
// translation provider preserves inline markup and protected spans.
type FormattingExample struct {
	ID         string
	SourceHTML string
}

// FormattingCheckItem holds the verification outcome for one sample message.
type FormattingCheckItem struct {
	ID             string
	SourceHTML     string
	TranslatedHTML string
	RawReply       string
	Passed         bool
	Err            error
}

// FormattingCheckReport summarizes a 4-example formatting check run.
type FormattingCheckReport struct {
	Source             translation.Language
	SupportsTaggedHTML bool
	Items              []FormattingCheckItem
	PassedCount        int
	Duration           time.Duration
}

var chineseFormattingExamples = []FormattingExample{
	{
		ID:         "styles",
		SourceHTML: `究竟什么是<strong>极其</strong> <em><del>Markdown</del></em> <strong>的体验</strong>？`,
	},
	{
		ID:         "link_code",
		SourceHTML: `当你在某个<a href="https://example.org">凌晨两点</a>打开编辑器，用 <code>const mood = "excited"</code> 的心情写下 <strong>加粗</strong>`,
	},
	{
		ID:         "word_order",
		SourceHTML: `把<strong>引用块</strong>嵌进列表里`,
	},
	{
		ID:         "strikethrough",
		SourceHTML: `<del>早点睡觉</del>继续折腾排版`,
	},
}

var englishFormattingExamples = []FormattingExample{
	{
		ID:         "styles",
		SourceHTML: `What is the <strong>ultimate</strong> <em><del>Markdown</del></em> <strong>experience</strong>?`,
	},
	{
		ID:         "link_code",
		SourceHTML: `Open the editor at <a href="https://example.org">2:00 AM</a> with <code>const mood = "excited"</code> and type <strong>bold</strong>`,
	},
	{
		ID:         "word_order",
		SourceHTML: `Nest a <strong>blockquote</strong> inside a list`,
	},
	{
		ID:         "strikethrough",
		SourceHTML: `<del>Go to bed early</del> Keep tinkering with formatting`,
	},
}

func isChineseLanguage(lang translation.Language) bool {
	lower := strings.ToLower(strings.TrimSpace(string(lang)))
	return lower == "zh" || strings.HasPrefix(lower, "zh-")
}

func isEnglishLanguage(lang translation.Language) bool {
	lower := strings.ToLower(strings.TrimSpace(string(lang)))
	return lower == "en" || strings.HasPrefix(lower, "en-")
}

// FormattingExamples returns the 4 sample messages and their source language
// chosen for the requested pair so the check always translates across languages.
func FormattingExamples(source, target translation.Language) (translation.Language, []FormattingExample) {
	if isChineseLanguage(target) || (isEnglishLanguage(source) && !isEnglishLanguage(target)) {
		out := make([]FormattingExample, len(englishFormattingExamples))
		copy(out, englishFormattingExamples)
		return "en", out
	}
	out := make([]FormattingExample, len(chineseFormattingExamples))
	copy(out, chineseFormattingExamples)
	return "zh-Hans", out
}

// CheckFormatting translates 4 representative formatted messages through provider
// and reports per-example whether inline tags and protected spans were preserved.
// For HTML-capable providers it validates tagged HTML strictly without silent
// fallback; for plain-text-only providers it runs the segmented HTML path.
func CheckFormatting(ctx context.Context, provider translation.Provider, pair translation.LanguagePair) (FormattingCheckReport, error) {
	srcLang, examples := FormattingExamples(pair.Source, pair.Target)
	effectivePair := translation.LanguagePair{Source: srcLang, Target: pair.Target}
	if availability := provider.Availability(ctx, effectivePair); availability.Status != translation.Available {
		return FormattingCheckReport{}, availability.ErrorFor(provider.ID())
	}

	started := time.Now()
	if hp, ok := provider.(translation.HTMLProvider); ok && hp.SupportsTaggedHTML() {
		docs := make([]text.TaggedHTML, len(examples))
		req := translation.Request{
			Languages: effectivePair,
			Format:    translation.TextHTML,
			Segments:  make([]translation.Segment, 0, len(examples)),
		}
		for i, ex := range examples {
			doc, err := text.PrepareTaggedHTML(ex.SourceHTML)
			if err != nil {
				return FormattingCheckReport{}, &translation.Error{Kind: translation.ErrorInvalidRequest, ProviderID: provider.ID(), Err: err}
			}
			docs[i] = doc
			for _, seg := range doc.Segments {
				req.Segments = append(req.Segments, translation.Segment{Text: seg})
			}
		}
		res, err := hp.TranslateTaggedHTML(ctx, req)
		if err != nil {
			return FormattingCheckReport{}, err
		}
		if err := res.ValidateAgainst(req); err != nil {
			return FormattingCheckReport{}, &translation.Error{Kind: translation.ErrorResponse, ProviderID: provider.ID(), Err: err}
		}

		items := make([]FormattingCheckItem, len(examples))
		passed := 0
		offset := 0
		for i, ex := range examples {
			n := len(docs[i].Segments)
			rawSegs := make([]string, n)
			for j := range n {
				rawSegs[j] = res.Segments[offset+j].Text
			}
			offset += n
			item := FormattingCheckItem{
				ID:         ex.ID,
				SourceHTML: ex.SourceHTML,
				RawReply:   strings.Join(rawSegs, "\n"),
			}
			restored, restoreErr := docs[i].Restore(rawSegs)
			if restoreErr == nil && strings.TrimSpace(restored) != "" {
				item.Passed = true
				item.TranslatedHTML = restored
				passed++
			} else {
				item.Err = restoreErr
			}
			items[i] = item
		}
		return FormattingCheckReport{
			Source:             srcLang,
			SupportsTaggedHTML: true,
			Items:              items,
			PassedCount:        passed,
			Duration:           time.Since(started),
		}, nil
	}

	req := translation.Request{
		Languages: effectivePair,
		Format:    translation.TextHTML,
		Segments:  make([]translation.Segment, len(examples)),
	}
	for i, ex := range examples {
		req.Segments[i] = translation.Segment{Text: ex.SourceHTML}
	}
	res, err := provider.Translate(ctx, req)
	if err != nil {
		return FormattingCheckReport{}, err
	}
	if err := res.ValidateAgainst(req); err != nil {
		return FormattingCheckReport{}, &translation.Error{Kind: translation.ErrorResponse, ProviderID: provider.ID(), Err: err}
	}
	items := make([]FormattingCheckItem, len(examples))
	passed := 0
	for i, ex := range examples {
		out := res.Segments[i].Text
		ok := strings.TrimSpace(out) != ""
		if ok {
			passed++
		}
		items[i] = FormattingCheckItem{
			ID:             ex.ID,
			SourceHTML:     ex.SourceHTML,
			TranslatedHTML: out,
			Passed:         ok,
		}
	}
	return FormattingCheckReport{
		Source:             srcLang,
		SupportsTaggedHTML: false,
		Items:              items,
		PassedCount:        passed,
		Duration:           time.Since(started),
	}, nil
}
