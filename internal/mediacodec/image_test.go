// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

func makeTestGIF(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		img := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
		img.SetColorIndex(0, 0, uint8(i%2))
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestIsAnimatedGIFMatchesDecoding(t *testing.T) {
	t.Parallel()
	pal := color.Palette{color.Black, color.White, color.Transparent}
	local := color.Palette{color.White, color.Black}
	for frames := 1; frames <= 3; frames++ {
		g := &gif.GIF{Config: image.Config{ColorModel: pal, Width: 300, Height: 200}}
		for i := range frames {
			p := pal
			if i%2 == 0 {
				p = local
			}
			img := image.NewPaletted(image.Rect(0, 0, 300, 200), p)
			for j := range img.Pix {
				img.Pix[j] = uint8(j * 7 % 13 % 2)
			}
			g.Image = append(g.Image, img)
			g.Delay = append(g.Delay, 5)
			g.Disposal = append(g.Disposal, gif.DisposalBackground)
		}
		var buf bytes.Buffer
		if err := gif.EncodeAll(&buf, g); err != nil {
			t.Fatal(err)
		}
		if got := IsAnimated(buf.Bytes()); got != (frames > 1) {
			t.Errorf("IsAnimated of %d frames = %v", frames, got)
		}
		// No cut-off file may panic or run past its end.
		for n := range buf.Len() {
			IsAnimated(buf.Bytes()[:n])
		}
	}
}

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIsAnimated(t *testing.T) {
	t.Parallel()
	if !IsAnimated(makeTestGIF(t, 2)) {
		t.Fatal("expected 2-frame GIF to be detected as animated")
	}
	if IsAnimated(makeTestGIF(t, 1)) {
		t.Fatal("expected 1-frame GIF not to be detected as animated")
	}

	// Minimal WebP VP8X header with animation flag (bit 0x02) set vs unset.
	animWebP := make([]byte, 30)
	copy(animWebP[0:4], "RIFF")
	copy(animWebP[8:12], "WEBP")
	copy(animWebP[12:16], "VP8X")
	animWebP[20] = 0x02
	if !IsAnimated(animWebP) {
		t.Fatal("expected VP8X animated WebP to be detected as animated")
	}
	animWebP[20] = 0x00
	if IsAnimated(animWebP) {
		t.Fatal("expected VP8X static WebP not to be detected as animated")
	}

	makePNG := func(numFrames uint32, withACTL bool) []byte {
		var buf bytes.Buffer
		buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
		writeChunk := func(typ string, payload []byte) {
			var hdr [8]byte
			binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)))
			copy(hdr[4:8], typ)
			buf.Write(hdr[:])
			buf.Write(payload)
			buf.Write([]byte{0, 0, 0, 0})
		}
		writeChunk("IHDR", make([]byte, 13))
		if withACTL {
			var actl [8]byte
			binary.BigEndian.PutUint32(actl[0:4], numFrames)
			writeChunk("acTL", actl[:])
		}
		writeChunk("IDAT", []byte{0})
		writeChunk("IEND", nil)
		return buf.Bytes()
	}
	if !IsAnimated(makePNG(2, true)) {
		t.Fatal("expected 2-frame APNG to be detected as animated")
	}
	if IsAnimated(makePNG(1, true)) {
		t.Fatal("expected 1-frame APNG not to be detected as animated")
	}
	if IsAnimated(makePNG(0, false)) {
		t.Fatal("expected static PNG not to be detected as animated")
	}
}

func TestDecodeRefusesPicturesOverTheAreaLimit(t *testing.T) {
	t.Parallel()
	// A PNG header declares its size, so a huge one costs a few bytes.
	huge := encodeTestPNG(t, 1, 1)
	binary.BigEndian.PutUint32(huge[16:], 20000)
	binary.BigEndian.PutUint32(huge[20:], 20000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := Decode(context.Background(), huge, 720); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("decode of a 20000x20000 header err = %v, want ErrImageTooLarge", err)
	}
	if _, err := Decode(context.Background(), encodeTestPNG(t, 64, 32), 720); err != nil {
		t.Fatalf("decode of a small picture: %v", err)
	}
}

func TestDecodeScalesDownKeepingColorAndAspect(t *testing.T) {
	t.Parallel()
	src := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	for i := range src.Pix {
		src.Pix[i] = [4]byte{0x20, 0x80, 0xc0, 0xff}[i%4]
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, err := Decode(context.Background(), buf.Bytes(), 720)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rect.Dx() != 720 || got.Rect.Dy() != 360 {
		t.Fatalf("scaled to %v, want 720x360", got.Rect)
	}
	if c := got.RGBAAt(400, 200); c != (color.RGBA{0x20, 0x80, 0xc0, 0xff}) {
		t.Fatalf("pixel = %v, want the source color", c)
	}
}
