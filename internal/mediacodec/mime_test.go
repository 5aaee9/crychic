// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"encoding/binary"
	"testing"
)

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

func ftyp(major string, compatible ...string) []byte {
	b := append([]byte("\x00\x00\x00\x00ftyp"), major+"\x00\x00\x00\x00"...)
	for _, c := range compatible {
		b = append(b, c...)
	}
	binary.BigEndian.PutUint32(b, uint32(len(b)))
	return b
}

func TestSniffMIME(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		sample []byte
		want   string
	}{
		{"avif", ftyp("avif", "avif", "mif1"), "image/avif"},
		{"heic", ftyp("heic", "mif1", "heic"), "image/heic"},
		{"mif1 holding HEVC", ftyp("mif1", "mif1", "heic"), "image/heic"},
		{"mif1 holding AV1", ftyp("mif1", "mif1", "avif"), "image/avif"},
		{"mif1 alone", ftyp("mif1", "mif1"), "image/heif"},
		{"brand past the box", append(ftyp("mif1", "mif1"), "avif"...), "image/heif"},
		{"mov", ftyp("qt  ", "qt  "), "video/quicktime"},
		{"iTunes audio", ftyp("M4A ", "mp42", "isom"), "audio/mp4"},
		{"mp4", ftyp("mp42", "isom"), "video/mp4"},
		{"audio or video", ftyp("isom", "iso6", "dash"), octetStream},
		{"jxl codestream", []byte("\xff\x0a\xfa\x1f"), "image/jxl"},
		{"jxl container", []byte("\x00\x00\x00\x0cJXL \r\n\x87\n"), "image/jxl"},
		{"cut off", []byte("\x00\x00\x00\x18ftypheic"), octetStream},
	}
	for _, tc := range tests {
		if got := SniffMIME(tc.sample); got != tc.want {
			t.Errorf("%s: SniffMIME = %q, want %q", tc.name, got, tc.want)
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
