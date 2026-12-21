// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"image"
	"testing"
)

func TestEncodeFollowsPolicy(t *testing.T) {
	t.Parallel()
	opaque := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 3; i < len(opaque.Pix); i += 4 {
		opaque.Pix[i] = 0xff
	}
	transparent := image.NewRGBA(image.Rect(0, 0, 4, 4))
	tests := []struct {
		img     *image.RGBA
		purpose Purpose
		want    string
	}{
		{opaque, PurposeThumbnail, "image/jpeg"},
		{transparent, PurposeThumbnail, "image/png"},
		{opaque, PurposeVideoThumbnail, "image/jpeg"},
		{opaque, PurposeEdited, "image/png"},
		{opaque, PurposeClipboard, "image/png"},
		{opaque, PurposeExport, "image/png"},
	}
	for _, tc := range tests {
		data, mimeType, err := Encode(tc.img, tc.purpose)
		if err != nil || len(data) == 0 {
			t.Fatalf("Encode(purpose %d) = %d bytes, %v", tc.purpose, len(data), err)
		}
		if mimeType != tc.want || SniffMIME(data) != tc.want {
			t.Errorf("Encode(purpose %d) = %s (sniffed %s), want %s", tc.purpose, mimeType, SniffMIME(data), tc.want)
		}
	}
	if _, _, err := Encode(opaque, Purpose(-1)); err == nil {
		t.Error("Encode with no policy succeeded")
	}
}

func TestEveryPurposeHasAPolicy(t *testing.T) {
	t.Parallel()
	for p := PurposeThumbnail; p <= PurposeExport; p++ {
		if _, ok := EncodePolicies[p]; !ok {
			t.Errorf("purpose %d has no encode policy", p)
		}
	}
}

func TestFormatsTable(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, f := range Formats {
		if seen[f.MIME] {
			t.Errorf("%s listed twice", f.MIME)
		}
		seen[f.MIME] = true
		if len(f.Decoders) == 0 {
			t.Errorf("%s has no decoder", f.MIME)
		}
	}
	if !IsAnimatableMIME(" Image/GIF ") || !IsAnimatableMIME("image/webp") || IsAnimatableMIME("image/png") || IsAnimatableMIME("image/jpeg") {
		t.Error("IsAnimatableMIME disagrees with the table")
	}
	if !IsVectorMIME("image/svg+xml") || IsVectorMIME("image/png") {
		t.Error("IsVectorMIME disagrees with the table")
	}
	if !NeedsPlaybackDecode([]byte("OggS\x00\x02")) || NeedsPlaybackDecode([]byte("ID3\x04")) || NeedsPlaybackDecode(nil) {
		t.Error("NeedsPlaybackDecode disagrees with the table")
	}
}
