// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pixel holds Crychic's one copy of each pixel conversion and
// scaler. Pictures are premultiplied RGBA (image.RGBA); camera and screen
// captures arrive as BGRA; video codecs exchange I420 (BT.601, limited
// range). Still pictures scale by area averaging, which keeps fine detail;
// live video scales by nearest neighbour, which keeps up with the frame rate.
package pixel

import "image"

// BGRA is a captured frame of 8-bit blue, green, red and alpha.
type BGRA struct {
	Pix                   []byte
	Width, Height, Stride int
}

// I420 is a planar YUV 4:2:0 frame: full-size Y, and U and V at half the
// width and height.
type I420 struct {
	Width, Height             int
	Y, U, V                   []byte
	YStride, UStride, VStride int
}

// NewI420 allocates an I420 frame of w×h, both even.
func NewI420(w, h int) I420 {
	return I420{Width: w, Height: h, Y: make([]byte, w*h), U: make([]byte, w*h/4), V: make([]byte, w*h/4), YStride: w, UStride: w / 2, VStride: w / 2}
}

// FitEven returns w×h scaled down to fit within maxEdge (0 keeps the
// size), keeping the aspect ratio, with both sides rounded down to even
// as I420 needs.
func FitEven(w, h, maxEdge int) (int, int) {
	if m := max(w, h); maxEdge > 0 && m > maxEdge {
		w = w * maxEdge / m
		h = h * maxEdge / m
	}
	return w &^ 1, h &^ 1
}

// ToI420 converts f to dst, scaling it by nearest neighbour to dst's size.
func (f BGRA) ToI420(dst I420) {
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

// ScaleNearest copies f into dst by nearest neighbour, keeping BGRA order.
func (f BGRA) ScaleNearest(dst BGRA) {
	for y := 0; y < dst.Height; y++ {
		src := f.Pix[y*f.Height/dst.Height*f.Stride:]
		out := dst.Pix[y*dst.Stride:]
		for x := 0; x < dst.Width; x++ {
			copy(out[4*x:4*x+4], src[4*(x*f.Width/dst.Width):])
		}
	}
}

// RGBA returns f as an opaque RGBA picture of w×h, scaled by nearest
// neighbour.
func (f BGRA) RGBA(w, h int) *image.RGBA {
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

// RGBA converts f to an opaque RGBA picture of its own size.
func (f I420) RGBA() *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			l := 298*(int(f.Y[y*f.YStride+x])-16) + 128
			u := int(f.U[y/2*f.UStride+x/2]) - 128
			v := int(f.V[y/2*f.VStride+x/2]) - 128
			i := y*out.Stride + x*4
			p := out.Pix[i : i+4]
			p[0] = byte(min(255, max(0, (l+409*v)>>8)))
			p[1] = byte(min(255, max(0, (l-100*u-208*v)>>8)))
			p[2] = byte(min(255, max(0, (l+516*u)>>8)))
			p[3] = 255
		}
	}
	return out
}
