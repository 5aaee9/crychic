// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import "image"

// areaScale downsizes by exact area averaging: each output pixel is the
// coverage-weighted mean of the source pixels under it, so fine lines and
// text do not alias at any ratio. xdraw.BiLinear would allocate a float64
// buffer of dstW×srcH×32 bytes, 35 MB per 800×800 JPEG on macOS; this
// keeps one row accumulator. Premultiplied channels average correctly.
func areaScale(src *image.RGBA, dw, dh int) *image.RGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	// In units where a source pixel spans dw (dh) and an output pixel spans
	// sw (sh), every overlap is an integer weight and each output sums to sw×sh.
	type tap struct{ src, w int }
	cols := make([][]tap, dw)
	for x := range dw {
		lo, hi := x*sw, (x+1)*sw
		for i := lo / dw; i*dw < hi; i++ {
			cols[x] = append(cols[x], tap{i, min(hi, (i+1)*dw) - max(lo, i*dw)})
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	acc := make([]uint64, 4*dw)
	total := uint64(sw) * uint64(sh)
	for y := range dh {
		clear(acc)
		lo, hi := y*sh, (y+1)*sh
		for j := lo / dh; j*dh < hi; j++ {
			wy := uint64(min(hi, (j+1)*dh) - max(lo, j*dh))
			row := src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+j):]
			for x, taps := range cols {
				for _, t := range taps {
					w := wy * uint64(t.w)
					p := row[4*t.src : 4*t.src+4]
					acc[4*x] += uint64(p[0]) * w
					acc[4*x+1] += uint64(p[1]) * w
					acc[4*x+2] += uint64(p[2]) * w
					acc[4*x+3] += uint64(p[3]) * w
				}
			}
		}
		out := dst.Pix[y*dst.Stride:]
		for i, v := range acc {
			out[i] = uint8((v + total/2) / total)
		}
	}
	return dst
}
