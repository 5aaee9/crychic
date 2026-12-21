// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"fmt"
	"image"
)

// Purpose names why Crychic encodes a picture, which decides its format.
type Purpose int

const (
	// PurposeThumbnail is a thumbnail sent with an upload or made in place
	// of the homeserver's.
	PurposeThumbnail Purpose = iota
	// PurposeVideoThumbnail is a still frame sent with a video upload.
	PurposeVideoThumbnail
	// PurposeEdited is a picture saved from the image editor.
	PurposeEdited
	// PurposeClipboard is a picture copied to the system clipboard.
	PurposeClipboard
	// PurposeExport is a screenshot of messages saved to a file.
	PurposeExport
)

// EncodePolicy is how a Purpose encodes: as JPEG at JPEGQuality, or as
// PNG. With JPEGWhenOpaque set, JPEG is kept for pictures with no
// transparency and PNG used otherwise.
type EncodePolicy struct {
	JPEGWhenOpaque bool
	JPEGQuality    int
}

// EncodePolicies is the one table of how Crychic encodes pictures.
// Thumbnails are JPEG unless transparent, to stay small; what the person
// made or copies stays lossless PNG.
var EncodePolicies = map[Purpose]EncodePolicy{
	PurposeThumbnail:      {JPEGWhenOpaque: true, JPEGQuality: 85},
	PurposeVideoThumbnail: {JPEGWhenOpaque: true, JPEGQuality: 85},
	PurposeEdited:         {},
	PurposeClipboard:      {},
	PurposeExport:         {},
}

// Encode encodes img for purpose and returns its bytes and MIME type.
func Encode(img *image.RGBA, purpose Purpose) ([]byte, string, error) {
	p, ok := EncodePolicies[purpose]
	if !ok {
		return nil, "", fmt.Errorf("mediacodec: no encode policy for purpose %d", purpose)
	}
	if p.JPEGWhenOpaque && img.Opaque() {
		data, err := encodeJPEG(img, p.JPEGQuality)
		return data, "image/jpeg", err
	}
	data, err := encodePNG(img)
	return data, "image/png", err
}
