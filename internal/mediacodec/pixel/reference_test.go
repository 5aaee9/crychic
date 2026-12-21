// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package pixel

import (
	"bytes"
	"image"
	"math/rand/v2"
	"testing"
)

// The conversions as their formulas read, a pixel at a time, which the fast
// ones must match byte for byte.

func referenceToI420(f BGRA, dst I420) {
	for y := 0; y < dst.Height; y++ {
		row := y * f.Height / dst.Height * f.Stride
		for x := 0; x < dst.Width; x++ {
			i := row + 4*(x*f.Width/dst.Width)
			b, g, r := int(f.Pix[i]), int(f.Pix[i+1]), int(f.Pix[i+2])
			dst.Y[y*dst.YStride+x] = byte(16 + ((66*r + 129*g + 25*b + 128) >> 8))
			if (x|y)&1 == 0 {
				j := (y/2)*dst.UStride + x/2
				dst.U[j] = byte(128 + ((-38*r - 74*g + 112*b + 128) >> 8))
				dst.V[j] = byte(128 + ((112*r - 94*g - 18*b + 128) >> 8))
			}
		}
	}
}

func referenceScaleNearest(f BGRA, dst BGRA) {
	for y := 0; y < dst.Height; y++ {
		src := f.Pix[y*f.Height/dst.Height*f.Stride:]
		out := dst.Pix[y*dst.Stride:]
		for x := 0; x < dst.Width; x++ {
			copy(out[4*x:4*x+4], src[4*(x*f.Width/dst.Width):])
		}
	}
}

func referenceBGRAToRGBA(f BGRA, w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := f.Pix[y*f.Height/h*f.Stride:]
		dst := img.Pix[y*img.Stride:]
		for x := range w {
			i := x * f.Width / w * 4
			j := x * 4
			dst[j], dst[j+1], dst[j+2], dst[j+3] = row[i+2], row[i+1], row[i], 255
		}
	}
	return img
}

func noise(n int) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

func TestConversionsMatchReference(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ w, h, dw, dh int }{
		{64, 48, 64, 48}, {65, 49, 32, 24}, {101, 77, 100, 76}, {16, 16, 40, 30}, {1920, 4, 960, 2}, {2, 2, 2, 2},
	} {
		src := BGRA{Pix: noise((4*tc.w + 12) * tc.h), Width: tc.w, Height: tc.h, Stride: 4*tc.w + 12}

		got, want := NewI420(tc.dw, tc.dh), NewI420(tc.dw, tc.dh)
		src.ToI420(got)
		referenceToI420(src, want)
		if !bytes.Equal(got.Y, want.Y) || !bytes.Equal(got.U, want.U) || !bytes.Equal(got.V, want.V) {
			t.Errorf("%+v: ToI420 differs from the reference", tc)
		}

		scaled := BGRA{Pix: make([]byte, (4*tc.dw+4)*tc.dh), Width: tc.dw, Height: tc.dh, Stride: 4*tc.dw + 4}
		wantScaled := scaled
		wantScaled.Pix = make([]byte, len(scaled.Pix))
		src.ScaleNearest(scaled)
		referenceScaleNearest(src, wantScaled)
		if !bytes.Equal(scaled.Pix, wantScaled.Pix) {
			t.Errorf("%+v: ScaleNearest differs from the reference", tc)
		}

		if !bytes.Equal(src.RGBA(tc.dw, tc.dh).Pix, referenceBGRAToRGBA(src, tc.dw, tc.dh).Pix) {
			t.Errorf("%+v: BGRA.RGBA differs from the reference", tc)
		}
	}
}

func BenchmarkConversions1080p(b *testing.B) {
	const w, h = 1920, 1080
	src := BGRA{Pix: noise(4 * w * h), Width: w, Height: h, Stride: 4 * w}
	yuv := NewI420(w, h)
	src.ToI420(yuv)
	scaled := BGRA{Pix: make([]byte, 4*1280*720), Width: 1280, Height: 720, Stride: 4 * 1280}
	b.Run("BGRAToI420", func(b *testing.B) {
		for b.Loop() {
			src.ToI420(yuv)
		}
	})
	b.Run("ScaleTo720p", func(b *testing.B) {
		for b.Loop() {
			src.ScaleNearest(scaled)
		}
	})
	b.Run("PreviewAt960", func(b *testing.B) {
		for b.Loop() {
			src.RGBA(960, 540)
		}
	})
}
