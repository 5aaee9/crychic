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
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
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
	if got := decodeQRImage(t, renderQR(code, 4, 0)); !bytes.Equal(got, data) {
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
		if n := code.GetWidth(); name == "long" && n < 45 {
			t.Fatalf("long link is version %d, want 7 or up", (n-17)/4)
		}
		avatar := clearQRAvatar(code)
		if got := decodeQRImage(t, renderQR(code, 3, avatar)); string(got) != link {
			t.Fatalf("%s: decoded %q, want %q", name, got, link)
		}
	}
}

func TestQRAvatarKeepsCorners(t *testing.T) {
	code, err := gozxing.NewBitMatrix(41, 41)
	if err != nil {
		t.Fatal(err)
	}
	if err := code.SetRegion(0, 0, 41, 41); err != nil {
		t.Fatal(err)
	}
	if diameter := clearQRAvatar(code); diameter != 8 {
		t.Fatalf("avatar diameter = %d, want 8", diameter)
	}
	for _, edge := range []int{16, 24} {
		if code.Get(20, edge) || code.Get(edge, 20) || !code.Get(edge, 16) || !code.Get(edge, 24) {
			t.Fatal("expected a clear margin on the axes and intact corner modules")
		}
	}
}

func TestRoundedShareQRDecodes(t *testing.T) {
	if nsgotest.PlatformTextEngine() == nil {
		t.Skip("no windowless canvas renderer")
	}
	for _, tc := range []struct {
		link  string
		level decoder.ErrorCorrectionLevel
	}{
		{"https://matrix.to/#/%23room:example.org", decoder.ErrorCorrectionLevel_L},
		{"https://matrix.to/#/@alice:example.org", decoder.ErrorCorrectionLevel_H},
		{"https://matrix.to/#/%21" + strings.Repeat("a", 43) + "?via=example.org&via=matrix.org", decoder.ErrorCorrectionLevel_H},
		{"https://matrix.to/#/%23" + strings.Repeat("r", 100) + ":example.org", decoder.ErrorCorrectionLevel_H},
	} {
		code, err := encodeQR([]byte(tc.link), tc.level)
		if err != nil {
			t.Fatal(err)
		}
		avatar := 0
		if tc.level == decoder.ErrorCorrectionLevel_H {
			avatar = clearQRAvatar(code)
		}
		for _, cell := range []float32{3, 6} {
			side := float32(code.GetWidth()+2*qrQuietZone) * cell
			d := core.NewDrawing(nil)
			d.SetFillColor(core.RGBA(0xffffff, 1)).FillRect(0, 0, side, side)
			d.Translate(qrQuietZone*cell, qrQuietZone*cell)
			drawQR(d, code, cell, true)
			if avatar > 0 {
				center, radius := float32(code.GetWidth())*cell/2, float32(avatar)*cell/2
				d.BeginPath().Ellipse(center, center, radius, radius).Fill()
			}
			img, err := nsgotest.Render(d, core.Size{Width: core.Points(side), Height: core.Points(side)}, 1)
			if err != nil {
				t.Fatal(err)
			}
			if got := decodeQRImage(t, img); string(got) != tc.link {
				t.Fatalf("cell %g: decoded %q, want %q", cell, got, tc.link)
			}
		}
	}
}

func renderQR(code *gozxing.BitMatrix, scale, avatar int) image.Image {
	side := (code.GetWidth() + 2*qrQuietZone) * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			dx, dy := 2*x+1-side, 2*y+1-side
			if dx*dx+dy*dy < avatar*avatar*scale*scale {
				continue
			}
			col, row := x/scale-qrQuietZone, y/scale-qrQuietZone
			if col < 0 || row < 0 || col >= code.GetWidth() || row >= code.GetHeight() || !code.Get(col, row) {
				img.SetGray(x, y, color.Gray{Y: 0xff})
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
