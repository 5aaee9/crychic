// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pronouns

import (
	"errors"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("她", 45)
	if got := Clean("  she/\nher\t "); got != "she/ her" {
		t.Fatalf("Clean whitespace = %q, want %q", got, "she/ her")
	}
	if got := Clean("she/her"); got != "she/her" {
		t.Fatalf("Clean = %q", got)
	}
	if got := Clean(long); len([]rune(got)) != MaxLength {
		t.Fatalf("Clean long rune count = %d, want %d", len([]rune(got)), MaxLength)
	}
	if got := Clean("a\x00b\nc"); got != "ab c" {
		t.Fatalf("Clean control characters = %q, want %q", got, "ab c")
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()
	if err := Validate(""); err != nil {
		t.Fatalf("empty summary: %v", err)
	}
	if err := Validate(strings.Repeat("a", MaxLength)); err != nil {
		t.Fatalf("max summary: %v", err)
	}
	if err := Validate(strings.Repeat("a", MaxLength+1)); !errors.Is(err, ErrTooLong) {
		t.Fatalf("too long error = %v, want ErrTooLong", err)
	}
	if err := Validate("she\nher"); err != nil {
		t.Fatalf("control characters should be cleaned, not rejected: %v", err)
	}
	if err := Validate(string([]byte{0xff, 'a'})); err != nil {
		t.Fatalf("invalid utf8 should be cleaned, not rejected: %v", err)
	}
}

func TestFromMapNewAndLegacy(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", MaxLength+5)
	cases := []struct {
		name   string
		fields map[string]any
		want   string
	}{
		{
			name:   "stable MSC4592 object ignored",
			fields: map[string]any{"m.pronouns": map[string]any{"summary": "she/her"}},
			want:   "",
		},
		{
			name:   "unstable MSC4592 object",
			fields: map[string]any{"com.girlkisserwx.pronouns": map[string]any{"summary": "they/them"}},
			want:   "they/them",
		},
		{
			name: "MSC4592 wins over MSC4247",
			fields: map[string]any{
				"io.fsky.nyx.pronouns":      []any{map[string]any{"language": "en", "summary": "old"}},
				"com.girlkisserwx.pronouns": map[string]any{"summary": "new"},
			},
			want: "new",
		},
		{
			name: "stable legacy array ignored",
			fields: map[string]any{"m.pronouns": []any{
				map[string]any{"language": "en", "summary": "it/its"},
				map[string]any{"language": "en", "summary": "she/her"},
			}},
			want: "",
		},
		{
			name: "legacy unstable array",
			fields: map[string]any{"io.fsky.nyx.pronouns": []any{
				map[string]any{"language": "en", "summary": "it/its"},
				map[string]any{"language": "en", "summary": "she/her"},
				map[string]any{"language": "en", "summary": "it/its"},
			}},
			want: "it/its she/her",
		},
		{
			name:   "limits rendered value",
			fields: map[string]any{"com.girlkisserwx.pronouns": map[string]any{"summary": long}},
			want:   strings.Repeat("x", MaxLength),
		},
		{
			name: "malformed values ignored",
			fields: map[string]any{
				"com.girlkisserwx.pronouns": map[string]any{"summary": 42},
				"io.fsky.nyx.pronouns":      map[string]any{"summary": "nope"},
			},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FromMap(tc.fields); got != tc.want {
				t.Fatalf("FromMap = %q, want %q", got, tc.want)
			}
		})
	}
}
