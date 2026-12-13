// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

// Language is a BCP 47 language tag. An empty source language requests detection.
type Language string

type LanguagePair struct {
	Source Language
	Target Language
}

type TextFormat string

const (
	TextPlain TextFormat = "plain"
	TextHTML  TextFormat = "html"
)

// Segment is one independently translated text. Its position identifies it in a request.
type Segment struct {
	Text string
}

// Request contains segments in the order expected in the result.
type Request struct {
	Languages LanguagePair
	Segments  []Segment
	Format    TextFormat
	// Context supplies optional surrounding text to providers that support it.
	Context string
}

// Validate checks the parts of a request common to all providers.
func (request Request) Validate() error {
	var cause error
	switch {
	case request.Languages.Target == "":
		cause = errors.New("target language is required")
	case len(request.Segments) == 0:
		cause = errors.New("at least one segment is required")
	case request.Format != TextPlain && request.Format != TextHTML:
		cause = fmt.Errorf("unknown text format %q", request.Format)
	default:
		for _, segment := range request.Segments {
			if !utf8.ValidString(segment.Text) {
				return &Error{Kind: ErrorInvalidRequest, Err: errors.New("translation text must be UTF-8")}
			}
		}
		return nil
	}
	return &Error{Kind: ErrorInvalidRequest, Err: cause}
}

type TranslatedSegment struct {
	Text string
	// SourceLanguage records the detected language when supplied by the provider.
	SourceLanguage Language
}

// Result contains one translated segment for each requested segment, in order.
type Result struct {
	Languages LanguagePair
	Segments  []TranslatedSegment
}

// ValidateAgainst checks the target language and segment count against a valid request.
func (result Result) ValidateAgainst(request Request) error {
	var cause error
	switch {
	case result.Languages.Target != request.Languages.Target:
		cause = fmt.Errorf("got target language %q, want %q", result.Languages.Target, request.Languages.Target)
	case len(result.Segments) != len(request.Segments):
		cause = fmt.Errorf("got %d segments, want %d", len(result.Segments), len(request.Segments))
	default:
		return nil
	}
	return &Error{Kind: ErrorResponse, Err: cause}
}
