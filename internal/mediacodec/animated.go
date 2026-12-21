// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"encoding/binary"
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
		return gifHasSecondFrame(data)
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

// gifHasSecondFrame walks a GIF's blocks up to its second image, without
// decompressing any pixels.
func gifHasSecondFrame(data []byte) bool {
	const (
		screenEnd       = 13 // signature and logical screen descriptor
		descriptorSize  = 10
		extensionBlock  = 0x21
		imageDescriptor = 0x2c
	)
	b := data[min(len(data), screenEnd):]
	b = b[min(len(b), gifColorTableSize(data[10])):]
	for frames := 0; len(b) > 0; {
		switch b[0] {
		case extensionBlock:
			b = b[min(len(b), 2):]
		case imageDescriptor:
			if frames++; frames > 1 {
				return true
			}
			if len(b) < descriptorSize {
				return false
			}
			// The LZW code size byte precedes the image's data.
			b = b[min(len(b), descriptorSize+gifColorTableSize(b[9])+1):]
		default:
			return false
		}
		for len(b) > 0 && b[0] != 0 {
			b = b[min(len(b), 1+int(b[0])):]
		}
		b = b[min(len(b), 1):]
	}
	return false
}

// gifColorTableSize returns the bytes of the color table a GIF descriptor's
// packed flags declare.
func gifColorTableSize(flags byte) int {
	if flags&0x80 == 0 {
		return 0
	}
	return 3 << (flags&7 + 1)
}
