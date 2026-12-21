// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"encoding/binary"
	"image/gif"
	"strings"
)

// IsAnimated reports whether data is a multi-frame GIF, animated WebP, or APNG.
func IsAnimated(data []byte) bool {
	if len(data) >= 30 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		if string(data[12:16]) == "VP8X" && data[20]&0x02 != 0 {
			return true
		}
		return false
	}
	if len(data) >= 14 && (string(data[0:6]) == "GIF87a" || string(data[0:6]) == "GIF89a") {
		g, err := gif.DecodeAll(bytes.NewReader(data))
		if err != nil || g == nil {
			return false
		}
		return len(g.Image) > 1
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		b := data[8:]
		for len(b) >= 12 {
			n := binary.BigEndian.Uint32(b[:4])
			if uint64(n)+12 > uint64(len(b)) {
				break
			}
			typ := string(b[4:8])
			if typ == "acTL" && n >= 8 {
				return binary.BigEndian.Uint32(b[8:12]) > 1
			}
			if typ == "IDAT" || typ == "IEND" {
				break
			}
			b = b[12+n:]
		}
	}
	return false
}

// IsAnimatableMIME reports whether mimeType names a format that may hold
// an animation: GIF, WebP or APNG.
func IsAnimatableMIME(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/gif", "image/webp", "image/apng":
		return true
	}
	return false
}
