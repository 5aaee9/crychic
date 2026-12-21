// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import "testing"

func TestFileMIME(t *testing.T) {
	t.Parallel()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	tests := []struct {
		name   string
		sample []byte
		hint   string
		want   string
	}{
		{"photo.txt", png, "text/plain", "image/png"},
		{"notes.json", nil, "text/markdown", "text/markdown"},
		{"notes.json", nil, "application/octet-stream", "application/json"},
		{"sticker.webp", nil, "", "image/webp"},
		{"drawing", []byte(testSVG), "text/plain", SVGMIME},
		{"data", []byte("hello"), "", "text/plain"},
		{"", nil, "", "application/octet-stream"},
		{"a.bin", nil, "application/json; charset=utf-8", "application/json"},
	}
	for _, tc := range tests {
		if got := FileMIME(tc.name, tc.sample, tc.hint); got != tc.want {
			t.Errorf("FileMIME(%q, %q, %q) = %q, want %q", tc.name, tc.sample, tc.hint, got, tc.want)
		}
	}
}

func TestExtMIME(t *testing.T) {
	t.Parallel()
	// Go's built-in table, which holds without a system mime.types.
	if got := ExtMIME("a.PNG"); got != "image/png" {
		t.Errorf("ExtMIME(a.PNG) = %q, want image/png", got)
	}
	if got := ExtMIME("README"); got != "" {
		t.Errorf("ExtMIME(README) = %q, want empty", got)
	}
}
