// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package providers

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"crychic/internal/translation"
)

func TestWebProvidersLive(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_WEB_TRANSLATION") != "1" {
		t.Skip("set CRYCHIC_TEST_WEB_TRANSLATION=1 to exercise public translation services")
	}
	for id, constructor := range providerConstructors {
		t.Run(id, func(t *testing.T) {
			provider := constructor(nil)
			for _, format := range []translation.TextFormat{translation.TextPlain, translation.TextHTML} {
				request := basicRequest()
				request.Format = format
				if format == translation.TextHTML {
					request.Segments = []translation.Segment{{Text: `<p>Hello <b>world</b> <code>keep_this()</code></p>`}}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				result, err := provider.Translate(ctx, request)
				cancel()
				if err != nil {
					t.Fatal(err)
				}
				if err := result.ValidateAgainst(request); err != nil {
					t.Fatal(err)
				}
				if result.Segments[0].Text == request.Segments[0].Text || result.Segments[0].Text == "" {
					t.Fatal("service returned unchanged or empty translation")
				}
				if format == translation.TextHTML && !strings.Contains(result.Segments[0].Text, "<code>keep_this()</code>") {
					t.Fatal("code was changed")
				}
				t.Logf("%s %s detected=%s result=%s", id, format, result.Languages.Source, result.Segments[0].Text)
			}
		})
	}
}
