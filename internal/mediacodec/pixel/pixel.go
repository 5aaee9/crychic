// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package pixel holds Crychic's one copy of each pixel conversion and
// scaler. Pictures are premultiplied RGBA (image.RGBA); camera and screen
// captures arrive as BGRA; video codecs exchange I420 (BT.601, limited
// range). Still pictures scale by area averaging, which keeps fine detail;
// live video scales by nearest neighbour, which keeps up with the frame rate.
package pixel

import (
	"encoding/binary"
	"image"
)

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
	columns := nearestColumns(f.Width, dst.Width)
	for y := range dst.Height {
		row := f.Pix[y*f.Height/dst.Height*f.Stride:][:4*f.Width]
		luma := dst.Y[y*dst.YStride:][:dst.Width]
		for x, i := range columns {
			p := row[i : i+4 : i+4]
			luma[x] = byte(16 + ((66*int32(p[2]) + 129*int32(p[1]) + 25*int32(p[0]) + 128) >> 8))
		}
		if y&1 != 0 {
			continue
		}
		u := dst.U[y/2*dst.UStride:][:(dst.Width+1)/2]
		v := dst.V[y/2*dst.VStride:][:len(u)]
		for j := range u {
			i := columns[2*j]
			p := row[i : i+4 : i+4]
			b, g, r := int32(p[0]), int32(p[1]), int32(p[2])
			u[j] = byte(128 + ((-38*r - 74*g + 112*b + 128) >> 8))
			v[j] = byte(128 + ((112*r - 94*g - 18*b + 128) >> 8))
		}
	}
}

// nearestColumns returns the byte offset in a source row of 4-byte pixels
// of the pixel each of to columns takes by nearest neighbour.
func nearestColumns(from, to int) []int {
	columns := make([]int, to)
	for x := range columns {
		columns[x] = x * from / to * 4
	}
	return columns
}

// ScaleNearest copies f into dst by nearest neighbour, keeping BGRA order.
func (f BGRA) ScaleNearest(dst BGRA) {
	columns := nearestColumns(f.Width, dst.Width)
	for y := range dst.Height {
		row := f.Pix[y*f.Height/dst.Height*f.Stride:][:4*f.Width]
		out := dst.Pix[y*dst.Stride:][:4*dst.Width]
		for x, i := range columns {
			binary.LittleEndian.PutUint32(out[4*x:], binary.LittleEndian.Uint32(row[i:]))
		}
	}
}

// RGBA returns f as an opaque RGBA picture of w×h, scaled by nearest
// neighbour.
func (f BGRA) RGBA(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	columns := nearestColumns(f.Width, w)
	for y := range h {
		row := f.Pix[y*f.Height/h*f.Stride:][:4*f.Width]
		out := img.Pix[y*img.Stride:][:4*w]
		for x, i := range columns {
			p := binary.LittleEndian.Uint32(row[i:])
			binary.LittleEndian.PutUint32(out[4*x:], 0xff000000|p&0xff<<16|p&0xff00|p>>16&0xff)
		}
	}
	return img
}

// Orient32 rotates a 4-byte-per-pixel image (BGRA or RGBA) clockwise by
// rotation degrees (0, 90, 180 or 270) and, when mirrored is true, flips the
// upright result horizontally. When rotation is 0 and mirrored is false it
// returns the input slice and dimensions unchanged.
func Orient32(pix []byte, w, h, stride, rotation int, mirrored bool) (out []byte, outW, outH, outStride int) {
	rot := ((rotation % 360) + 360) % 360
	switch {
	case rot >= 45 && rot < 135:
		rot = 90
	case rot >= 135 && rot < 225:
		rot = 180
	case rot >= 225 && rot < 315:
		rot = 270
	default:
		rot = 0
	}
	if rot == 0 && !mirrored {
		return pix, w, h, stride
	}
	if w <= 0 || h <= 0 || stride < 4*w || len(pix) < (h-1)*stride+4*w {
		return pix, w, h, stride
	}
	outW, outH = w, h
	if rot == 90 || rot == 270 {
		outW, outH = h, w
	}
	outStride = 4 * outW
	out = make([]byte, outStride*outH)
	switch {
	case rot == 0 && mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			dst := out[y*outStride : y*outStride+4*w]
			for x := range w {
				binary.LittleEndian.PutUint32(dst[4*(w-1-x):], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	case rot == 90 && !mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			dx := h - 1 - y
			for x := range w {
				binary.LittleEndian.PutUint32(out[x*outStride+4*dx:], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	case rot == 90 && mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			for x := range w {
				binary.LittleEndian.PutUint32(out[x*outStride+4*y:], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	case rot == 180 && !mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			dst := out[(h-1-y)*outStride : (h-1-y)*outStride+4*w]
			for x := range w {
				binary.LittleEndian.PutUint32(dst[4*(w-1-x):], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	case rot == 180 && mirrored:
		for y := range h {
			copy(out[(h-1-y)*outStride:], pix[y*stride:y*stride+4*w])
		}
	case rot == 270 && !mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			for x := range w {
				binary.LittleEndian.PutUint32(out[(w-1-x)*outStride+4*y:], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	case rot == 270 && mirrored:
		for y := range h {
			src := pix[y*stride : y*stride+4*w]
			dx := h - 1 - y
			for x := range w {
				binary.LittleEndian.PutUint32(out[(w-1-x)*outStride+4*dx:], binary.LittleEndian.Uint32(src[4*x:]))
			}
		}
	}
	return out, outW, outH, outStride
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
