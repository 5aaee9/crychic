// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package translation

import (
	"errors"
	"testing"
)

func TestRequestValidate(t *testing.T) {
	valid := Request{Languages: LanguagePair{Target: "zh-Hans"}, Segments: []Segment{{Text: "hello"}, {Text: "world"}}, Format: TextPlain}
	for _, format := range []TextFormat{TextPlain, TextHTML} {
		request := valid
		request.Format = format
		if err := request.Validate(); err != nil {
			t.Fatalf("valid %q request with source detection: %v", format, err)
		}
	}
	for name, change := range map[string]func(*Request){
		"target missing":   func(request *Request) { request.Languages.Target = "" },
		"segments missing": func(request *Request) { request.Segments = nil },
		"invalid UTF-8":    func(request *Request) { request.Segments = []Segment{{Text: "\xff"}} },
		"unknown format":   func(request *Request) { request.Format = "markdown" },
	} {
		t.Run(name, func(t *testing.T) {
			request := valid
			change(&request)
			requireErrorKind(t, request.Validate(), ErrorInvalidRequest)
		})
	}
}

func TestResultValidateAgainst(t *testing.T) {
	request := Request{Languages: LanguagePair{Target: "en"}, Segments: []Segment{{Text: "bonjour"}, {Text: "hallo"}}, Format: TextPlain}
	valid := Result{Languages: request.Languages, Segments: []TranslatedSegment{{Text: "hello", SourceLanguage: "fr"}, {Text: "hello", SourceLanguage: "de"}}}
	if err := valid.ValidateAgainst(request); err != nil {
		t.Fatalf("valid result with per-segment source detection: %v", err)
	}
	for name, change := range map[string]func(*Result){
		"wrong target":    func(result *Result) { result.Languages.Target = "de" },
		"missing segment": func(result *Result) { result.Segments = result.Segments[:1] },
		"extra segment":   func(result *Result) { result.Segments = append(result.Segments, TranslatedSegment{Text: "goodbye"}) },
	} {
		t.Run(name, func(t *testing.T) {
			result := valid
			change(&result)
			requireErrorKind(t, result.ValidateAgainst(request), ErrorResponse)
		})
	}
}

func TestHashSegmentsPreservesBoundariesAndOrder(t *testing.T) {
	original := []Segment{{Text: "a"}, {Text: "bc"}}
	originalHash := HashSegments(original)
	for name, segments := range map[string][]Segment{
		"different boundaries": {{Text: "ab"}, {Text: "c"}},
		"different order":      {{Text: "bc"}, {Text: "a"}},
		"extra empty segment":  {{Text: "a"}, {Text: "bc"}, {}},
	} {
		t.Run(name, func(t *testing.T) {
			if HashSegments(segments) == originalHash {
				t.Fatal("distinct segments reused a hash")
			}
		})
	}
	if HashSegments([]Segment{{Text: "a"}, {Text: "bc"}}) != originalHash {
		t.Fatal("identical segment content produced distinct hashes")
	}
}

func TestErrorPreservesCause(t *testing.T) {
	cause := errors.New("upstream failure")
	err := &Error{Kind: ErrorRateLimited, ProviderID: "provider", Err: cause}
	if !errors.Is(err, cause) {
		t.Fatal("provider cause was lost")
	}
}

func requireErrorKind(t *testing.T, err error, kind ErrorKind) {
	t.Helper()
	var translationErr *Error
	if !errors.As(err, &translationErr) || translationErr.Kind != kind {
		t.Fatalf("got %v, want translation error %q", err, kind)
	}
}
