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

func TestNV12Orient(t *testing.T) {
	t.Parallel()
	// 4x2 NV12 frame with padded strides:
	// Y (4x2):  0 1 2 3 / 4 5 6 7
	// UV (2x1 pairs): (10,20) (30,40)
	const w, h, yStride, uvStride = 4, 2, 6, 6
	yBuf := make([]byte, h*yStride)
	copy(yBuf[0:], []byte{0, 1, 2, 3})
	copy(yBuf[yStride:], []byte{4, 5, 6, 7})
	uvBuf := make([]byte, uvStride)
	copy(uvBuf, []byte{10, 20, 30, 40})
	src := NV12{Width: w, Height: h, Y: yBuf, UV: uvBuf, YStride: yStride, UVStride: uvStride}

	// Zero rotation without mirror returns the input unchanged.
	same := src.Orient(0, false)
	if &same.Y[0] != &src.Y[0] || same.Width != w || same.Height != h {
		t.Fatalf("NV12.Orient(0, false) did not keep input unchanged")
	}

	readY := func(f NV12) []byte {
		var out []byte
		for y := range f.Height {
			out = append(out, f.Y[y*f.YStride:y*f.YStride+f.Width]...)
		}
		return out
	}
	readUV := func(f NV12) []byte {
		cW, cH := (f.Width+1)/2, (f.Height+1)/2
		var out []byte
		for y := range cH {
			out = append(out, f.UV[y*f.UVStride:y*f.UVStride+2*cW]...)
		}
		return out
	}

	cases := []struct {
		rot      int
		mirrored bool
		wantW    int
		wantH    int
		wantY    []byte
		wantUV   []byte
	}{
		{0, true, 4, 2, []byte{3, 2, 1, 0, 7, 6, 5, 4}, []byte{30, 40, 10, 20}},
		{90, false, 2, 4, []byte{4, 0, 5, 1, 6, 2, 7, 3}, []byte{10, 20, 30, 40}},
		{90, true, 2, 4, []byte{0, 4, 1, 5, 2, 6, 3, 7}, []byte{10, 20, 30, 40}},
		{180, false, 4, 2, []byte{7, 6, 5, 4, 3, 2, 1, 0}, []byte{30, 40, 10, 20}},
		{180, true, 4, 2, []byte{4, 5, 6, 7, 0, 1, 2, 3}, []byte{10, 20, 30, 40}},
		{270, false, 2, 4, []byte{3, 7, 2, 6, 1, 5, 0, 4}, []byte{30, 40, 10, 20}},
		{270, true, 2, 4, []byte{7, 3, 6, 2, 5, 1, 4, 0}, []byte{30, 40, 10, 20}},
	}
	for _, tc := range cases {
		got := src.Orient(tc.rot, tc.mirrored)
		if got.Width != tc.wantW || got.Height != tc.wantH {
			t.Errorf("NV12.Orient(%d, %v) size = %dx%d, want %dx%d", tc.rot, tc.mirrored, got.Width, got.Height, tc.wantW, tc.wantH)
			continue
		}
		if gy := readY(got); string(gy) != string(tc.wantY) {
			t.Errorf("NV12.Orient(%d, %v) Y = %v, want %v", tc.rot, tc.mirrored, gy, tc.wantY)
		}
		if guv := readUV(got); string(guv) != string(tc.wantUV) {
			t.Errorf("NV12.Orient(%d, %v) UV = %v, want %v", tc.rot, tc.mirrored, guv, tc.wantUV)
		}
	}

	// Invalid / empty NV12 does not panic.
	if empty := (NV12{Width: 4, Height: 2}).Orient(90, false); empty.Width != 4 || empty.Height != 2 {
		t.Fatalf("empty NV12.Orient = %+v", empty)
	}
}

func TestNV12ScaleAndRGBA(t *testing.T) {
	t.Parallel()
	// Solid red in BT.601 limited range: Y=81, U=90, V=240.
	src := NewNV12(8, 6)
	for i := range src.Y {
		src.Y[i] = 81
	}
	for i := 0; i < len(src.UV); i += 2 {
		src.UV[i], src.UV[i+1] = 90, 240
	}
	scaled := NewNV12(4, 4)
	src.ScaleNearest(scaled)
	got := scaled.RGBA(4, 4).RGBAAt(2, 2)
	if got.R < 245 || got.G > 10 || got.B > 10 || got.A != 255 {
		t.Fatalf("scaled NV12 RGBA = %v, want red", got)
	}
}
