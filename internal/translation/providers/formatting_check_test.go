// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"crychic/internal/translation"
	"crychic/internal/translation/text"
)

func TestCheckFormattingTaggedPassAndPartialFailure(t *testing.T) {
	t.Run("all 4 pass on tagged provider", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			texts := readTexts(t, GoogleWebID, r)
			if len(texts) != 4 {
				t.Errorf("got %d segments, want 4", len(texts))
			}
			replies := []string{
				`What is the <b id="1">ultimate</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">experience</b>?`,
				`Open the editor at <a id="1">2:00 AM</a>, feeling <span id="2" translate="no">X0</span>, and write <b id="3">bold</b>`,
				`Nest a <b id="1">blockquote</b> inside a list`,
				`<del id="1">Go to bed early</del> Keep tinkering with formatting`,
			}
			writeTranslations(t, GoogleWebID, w, r, replies)
		}))
		defer server.Close()
		provider := testWebProvider(GoogleWebID, server.Client(), server.URL)
		report, err := CheckFormatting(t.Context(), provider, translation.LanguagePair{Target: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if !report.SupportsTaggedHTML || report.PassedCount != 4 || len(report.Items) != 4 {
			t.Fatalf("report = %+v", report)
		}
		if !strings.Contains(report.Items[1].TranslatedHTML, `href="https://example.org"`) ||
			!strings.Contains(report.Items[1].TranslatedHTML, `<code>const mood = &#34;excited&#34;</code>`) {
			t.Fatalf("item 1 HTML = %q", report.Items[1].TranslatedHTML)
		}
	})

	t.Run("reports per-example tag mismatch without falling back", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			replies := []string{
				`What is the <b id="1">ultimate</b> <i id="2"><del id="3">Markdown</del></i> <b id="4">experience</b>?`,
				`Open the editor at 2:00 AM with const mood and write bold`, // dropped all tags!
				`Nest a <b id="1">blockquote</b> inside a list`,
				`<del id="1">Go to bed early</del> Keep tinkering`,
			}
			writeTranslations(t, GoogleWebID, w, r, replies)
		}))
		defer server.Close()
		provider := testWebProvider(GoogleWebID, server.Client(), server.URL)
		report, err := CheckFormatting(t.Context(), provider, translation.LanguagePair{Target: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if report.PassedCount != 3 || report.Items[1].Passed || !errors.Is(report.Items[1].Err, text.ErrTaggedHTMLMismatch) {
			t.Fatalf("unexpected partial failure report: %+v", report)
		}
	})

	t.Run("uses english examples when target is chinese", func(t *testing.T) {
		src, examples := FormattingExamples("", "zh-Hans")
		if src != "en" || len(examples) != 4 || !strings.Contains(examples[0].SourceHTML, "ultimate") {
			t.Fatalf("examples = %s, %+v", src, examples)
		}
	})

	t.Run("segmented provider runs without tagged mode", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			texts := readTexts(t, MicrosoftEdgeID, r)
			writeTranslations(t, MicrosoftEdgeID, w, r, texts)
		}))
		defer server.Close()
		provider := testWebProvider(MicrosoftEdgeID, server.Client(), server.URL)
		report, err := CheckFormatting(t.Context(), provider, translation.LanguagePair{Target: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if report.SupportsTaggedHTML || report.PassedCount != 4 {
			t.Fatalf("segmented report = %+v", report)
		}
	})
}
