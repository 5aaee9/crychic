// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
)

func TestEncodeQRRoundTripsBinary(t *testing.T) {
	// Matrix verification payloads are binary: header, mode, keys and secret.
	data := append([]byte("MATRIX\x02\x02\x00\x24"), make([]byte, 64+16)...)
	for i := range data[10:] {
		data[10+i] = byte(i*37 + 200)
	}
	code, err := encodeQR(data, decoder.ErrorCorrectionLevel_L)
	if err != nil {
		t.Fatal(err)
	}
	if got := decodeQRImage(t, renderQR(code, 4, nil)); !bytes.Equal(got, data) {
		t.Fatalf("decoded %x, want %x", got, data)
	}
}

func TestQRWithAvatarDecodes(t *testing.T) {
	links := map[string]string{
		"user": "https://matrix.to/#/@alice:example.org",
		"room": "https://matrix.to/#/!" + strings.Repeat("a", 43) + "?via=example.org&via=matrix.org&via=example.com",
		// Long enough for version 7 and up, where an alignment pattern sits
		// in the middle of the code under the avatar.
		"long": "https://matrix.to/#/%23" + strings.Repeat("r", 100) + ":example.org",
	}
	for name, link := range links {
		code, err := encodeQR([]byte(link), decoder.ErrorCorrectionLevel_H)
		if err != nil {
			t.Fatal(err)
		}
		n := code.GetWidth()
		start, side := qrHole(n)
		if name == "long" && n < 45 {
			t.Fatalf("long link is version %d, want 7 or up", (n-17)/4)
		}
		inHole := func(x, y int) bool {
			return x >= start && x < start+side && y >= start && y < start+side
		}
		// A dark avatar covers everything in the hole but its light margin.
		inAvatar := func(x, y int) bool {
			return x > start && x < start+side-1 && y > start && y < start+side-1
		}
		img := renderQR(code, 3, func(x, y int) (bool, bool) {
			if inAvatar(x, y) {
				return true, true
			}
			return false, inHole(x, y)
		})
		if got := decodeQRImage(t, img); string(got) != link {
			t.Fatalf("%s: decoded %q, want %q", name, got, link)
		}
	}
}

// renderQR draws code at scale pixels per module inside the quiet zone.
// override, when non-nil, replaces a module's color where it reports ok.
func renderQR(code *gozxing.BitMatrix, scale int, override func(x, y int) (dark, ok bool)) image.Image {
	n := code.GetWidth()
	side := (n + 2*qrQuietZone) * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for y := range n {
		for x := range n {
			dark := code.Get(x, y)
			if override != nil {
				if d, ok := override(x, y); ok {
					dark = d
				}
			}
			if !dark {
				continue
			}
			for dy := range scale {
				for dx := range scale {
					img.SetGray((x+qrQuietZone)*scale+dx, (y+qrQuietZone)*scale+dy, color.Gray{})
				}
			}
		}
	}
	return img
}

func decodeQRImage(t *testing.T, img image.Image) []byte {
	t.Helper()
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_CHARACTER_SET: "ISO-8859-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, r := range res.GetText() {
		got = append(got, byte(r))
	}
	return got
}
