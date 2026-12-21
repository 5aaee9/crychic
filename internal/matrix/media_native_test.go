// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package matrix

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/mediacodec"
)

// encodeTestTIFF builds a minimal uncompressed 24-bit RGB little-endian TIFF.
// Crychic registers no Go TIFF decoder, so decoding this proves the native OS
// decoder ran ahead of the Go fallback.
func encodeTestTIFF(w, h int, c color.RGBA) []byte {
	const (
		headerLen = 8
		ifdOffset = headerLen
		numTags   = 9
		ifdLen    = 2 + numTags*12 + 4
		bpsOffset = ifdOffset + ifdLen
		pixOffset = bpsOffset + 6
	)
	pixLen := w * h * 3
	buf := make([]byte, pixOffset+pixLen)
	buf[0], buf[1] = 'I', 'I'
	binary.LittleEndian.PutUint16(buf[2:4], 42)
	binary.LittleEndian.PutUint32(buf[4:8], ifdOffset)

	pos := ifdOffset
	binary.LittleEndian.PutUint16(buf[pos:pos+2], numTags)
	pos += 2
	putTag := func(tag, typ uint16, count, val uint32) {
		binary.LittleEndian.PutUint16(buf[pos:pos+2], tag)
		binary.LittleEndian.PutUint16(buf[pos+2:pos+4], typ)
		binary.LittleEndian.PutUint32(buf[pos+4:pos+8], count)
		binary.LittleEndian.PutUint32(buf[pos+8:pos+12], val)
		pos += 12
	}
	const (
		typeShort = 3
		typeLong  = 4
	)
	putTag(256, typeLong, 1, uint32(w))      // ImageWidth
	putTag(257, typeLong, 1, uint32(h))      // ImageLength
	putTag(258, typeShort, 3, bpsOffset)     // BitsPerSample (8,8,8)
	putTag(259, typeShort, 1, 1)             // Compression = None
	putTag(262, typeShort, 1, 2)             // PhotometricInterpretation = RGB
	putTag(273, typeLong, 1, pixOffset)      // StripOffsets
	putTag(277, typeShort, 1, 3)             // SamplesPerPixel = 3
	putTag(278, typeLong, 1, uint32(h))      // RowsPerStrip
	putTag(279, typeLong, 1, uint32(pixLen)) // StripByteCounts
	binary.LittleEndian.PutUint32(buf[pos:pos+4], 0)

	binary.LittleEndian.PutUint16(buf[bpsOffset+0:bpsOffset+2], 8)
	binary.LittleEndian.PutUint16(buf[bpsOffset+2:bpsOffset+4], 8)
	binary.LittleEndian.PutUint16(buf[bpsOffset+4:bpsOffset+6], 8)
	for i := pixOffset; i < len(buf); i += 3 {
		buf[i+0] = c.R
		buf[i+1] = c.G
		buf[i+2] = c.B
	}
	return buf
}

func TestNativeFirstDecodesFormatGoCannot(t *testing.T) {
	t.Parallel()
	raw := encodeTestTIFF(32, 16, color.RGBA{0x33, 0x77, 0xbb, 0xff})
	if _, _, err := image.DecodeConfig(bytes.NewReader(raw)); !errors.Is(err, image.ErrFormat) {
		t.Fatalf("Go image.DecodeConfig(tiff) = %v, want image.ErrFormat", err)
	}
	ctx := context.Background()
	if _, _, err := core.ProbeImage(ctx, raw); err != nil {
		t.Skipf("native decoder unavailable for TIFF in this environment: %v", err)
	}

	w, h, err := mediacodec.Probe(ctx, raw)
	if err != nil || w != 32 || h != 16 {
		t.Fatalf("probeImageBytes(tiff) = (%d, %d, %v), want (32, 16, nil)", w, h, err)
	}

	mm := newServedMediaManager(t, func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/tiff")
		_, _ = rw.Write(raw)
	})
	mi, err := mm.Fetch(ctx, MediaRef{
		MXC:  "mxc://example.org/photo.tiff",
		MIME: "image/tiff",
		Use:  MediaPreview,
		Size: 16,
	})
	if err != nil || mi == nil || mi.RGBA == nil {
		t.Fatalf("Fetch(MediaPreview TIFF) = %+v, %v; want native-decoded RGBA", mi, err)
	}
	if mi.RGBA.Rect.Dx() != 16 || mi.RGBA.Rect.Dy() != 8 {
		t.Fatalf("Fetch(MediaPreview TIFF) size = %v, want 16x8", mi.RGBA.Rect)
	}
	if px := mi.RGBA.RGBAAt(8, 4); px != (color.RGBA{0x33, 0x77, 0xbb, 0xff}) {
		t.Fatalf("Fetch(MediaPreview TIFF) pixel = %v, want {51 119 187 255}", px)
	}

	tiffPath := filepath.Join(t.TempDir(), "photo.tiff")
	if err := os.WriteFile(tiffPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	pw, ph, err := mediacodec.ProbeFile(ctx, tiffPath)
	if err != nil || pw != 32 || ph != 16 {
		t.Fatalf("probeImageFile(tiff) = (%d, %d, %v), want (32, 16, nil)", pw, ph, err)
	}
	local, err := DecodeLocalMedia(tiffPath, 16)
	if err != nil || local == nil || local.RGBA == nil || local.RGBA.Rect.Dx() != 16 || local.RGBA.Rect.Dy() != 8 {
		t.Fatalf("DecodeLocalMedia(tiff) = %+v, %v", local, err)
	}
}
