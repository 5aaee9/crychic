// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pixel

import (
	"image/color"
	"testing"
)

func solidBGRA(w, h int, b, g, r byte) BGRA {
	f := BGRA{Pix: make([]byte, 4*w*h+8), Width: w, Height: h, Stride: 4 * w}
	for i := 0; i < 4*w*h; i += 4 {
		f.Pix[i], f.Pix[i+1], f.Pix[i+2], f.Pix[i+3] = b, g, r, 0xff
	}
	return f
}

func TestFitEven(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ w, h, limit, wantW, wantH int }{
		{1920, 1080, 640, 640, 360},
		{1080, 1920, 960, 540, 960},
		{641, 481, 0, 640, 480},
	} {
		if w, h := FitEven(tc.w, tc.h, tc.limit); w != tc.wantW || h != tc.wantH {
			t.Errorf("FitEven(%d, %d, %d) = %dx%d, want %dx%d", tc.w, tc.h, tc.limit, w, h, tc.wantW, tc.wantH)
		}
	}
}

func TestBGRAThroughI420KeepsColor(t *testing.T) {
	t.Parallel()
	src := solidBGRA(66, 50, 0x30, 0x90, 0xe0)
	dst := NewI420(32, 24)
	src.ToI420(dst)
	got := dst.RGBA().RGBAAt(10, 10)
	want := color.RGBA{0xe0, 0x90, 0x30, 0xff}
	near := func(a, b uint8) bool { return a+3 >= b && b+3 >= a }
	if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) || got.A != 0xff {
		t.Fatalf("round trip = %v, want about %v", got, want)
	}
}

func TestBGRAScalesAndSwizzles(t *testing.T) {
	t.Parallel()
	src := solidBGRA(8, 6, 1, 2, 3)
	dst := BGRA{Pix: make([]byte, 4*4*3), Width: 4, Height: 3, Stride: 16}
	src.ScaleNearest(dst)
	if p := dst.Pix[4*5 : 4*5+4]; p[0] != 1 || p[1] != 2 || p[2] != 3 {
		t.Fatalf("ScaleNearest pixel = %v, want BGRA order kept", p)
	}
	if c := src.RGBA(4, 3).RGBAAt(2, 1); c != (color.RGBA{3, 2, 1, 0xff}) {
		t.Fatalf("RGBA pixel = %v, want {3 2 1 255}", c)
	}
}

func TestOrient32(t *testing.T) {
	t.Parallel()
	// 3x2 image with padded stride (16 bytes per row instead of 12):
	//   A B C
	//   D E F
	const w, h, stride = 3, 2, 16
	pix := make([]byte, h*stride)
	put := func(x, y int, tag byte) {
		i := y*stride + 4*x
		pix[i], pix[i+1], pix[i+2], pix[i+3] = tag, tag+1, tag+2, 0xff
	}
	put(0, 0, 'A')
	put(1, 0, 'B')
	put(2, 0, 'C')
	put(0, 1, 'D')
	put(1, 1, 'E')
	put(2, 1, 'F')

	tags := func(b []byte, bw, bh, bstride int) string {
		var out []byte
		for y := range bh {
			for x := range bw {
				out = append(out, b[y*bstride+4*x])
			}
		}
		return string(out)
	}

	// Zero rotation without mirror returns the input unchanged.
	same, sw, sh, ss := Orient32(pix, w, h, stride, 0, false)
	if &same[0] != &pix[0] || sw != w || sh != h || ss != stride {
		t.Fatalf("Orient32(0, false) did not keep input unchanged")
	}

	cases := []struct {
		rot      int
		mirrored bool
		wantW    int
		wantH    int
		want     string
	}{
		{0, false, 3, 2, "ABCDEF"},
		{360, false, 3, 2, "ABCDEF"},
		{0, true, 3, 2, "CBAFED"},
		{90, false, 2, 3, "DAEBFC"},
		{90, true, 2, 3, "ADBECF"},
		{180, false, 3, 2, "FEDCBA"},
		{180, true, 3, 2, "DEFABC"},
		{270, false, 2, 3, "CFBEAD"},
		{-90, false, 2, 3, "CFBEAD"},
		{270, true, 2, 3, "FCEBDA"},
	}
	for _, tc := range cases {
		out, ow, oh, os := Orient32(pix, w, h, stride, tc.rot, tc.mirrored)
		if ow != tc.wantW || oh != tc.wantH {
			t.Errorf("Orient32(rot=%d, mirrored=%v) size = %dx%d, want %dx%d", tc.rot, tc.mirrored, ow, oh, tc.wantW, tc.wantH)
			continue
		}
		if got := tags(out, ow, oh, os); got != tc.want {
			t.Errorf("Orient32(rot=%d, mirrored=%v) = %q, want %q", tc.rot, tc.mirrored, got, tc.want)
		}
		if tc.rot != 0 || tc.mirrored {
			// Verify all 4 bytes of each pixel stayed intact.
			for y := range oh {
				for x := range ow {
					i := y*os + 4*x
					tag := out[i]
					if out[i+1] != tag+1 || out[i+2] != tag+2 || out[i+3] != 0xff {
						t.Fatalf("Orient32(rot=%d, mirrored=%v) corrupted pixel at (%d,%d): %v", tc.rot, tc.mirrored, x, y, out[i:i+4])
					}
				}
			}
		}
	}

	// Short or empty buffers do not panic.
	if out, ow, oh, _ := Orient32(nil, 4, 2, 16, 90, false); out != nil || ow != 4 || oh != 2 {
		t.Fatalf("Orient32(nil) = (%v, %d, %d)", out, ow, oh)
	}
}
