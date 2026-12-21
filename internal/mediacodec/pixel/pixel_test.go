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
