// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
)

type editorTool uint8

const (
	editorToolNone editorTool = iota
	editorToolDraw
	editorToolBlur
	editorToolMosaic
	editorToolCrop
)

type editorColorSwatch struct {
	Name string
	Hex  uint32
	RGBA color.RGBA
}

var editorColorSwatches = []editorColorSwatch{
	{Name: "Red", Hex: 0xf38ba8, RGBA: color.RGBA{R: 0xf3, G: 0x8b, B: 0xa8, A: 0xff}},
	{Name: "Yellow", Hex: 0xf9e2af, RGBA: color.RGBA{R: 0xf9, G: 0xe2, B: 0xaf, A: 0xff}},
	{Name: "Green", Hex: 0xa6e3a1, RGBA: color.RGBA{R: 0xa6, G: 0xe3, B: 0xa1, A: 0xff}},
	{Name: "Blue", Hex: 0x89b4fa, RGBA: color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff}},
	{Name: "White", Hex: 0xffffff, RGBA: color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}},
	{Name: "Black", Hex: 0x11111b, RGBA: color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}},
}

func encodeRGBAPNG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if b.Min.X == 0 && b.Min.Y == 0 && len(dst.Pix) == len(src.Pix) && dst.Stride == src.Stride {
		copy(dst.Pix, src.Pix)
		return dst
	}
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func rotateRGBA90CW(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := dst.PixOffset(h-1-y, x)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func rotateRGBA90CCW(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := dst.PixOffset(y, w-1-x)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func cropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	if src == nil {
		return nil
	}
	clamped := r.Canon().Intersect(src.Bounds())
	if clamped.Dx() < 2 || clamped.Dy() < 2 {
		return cloneRGBA(src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx(), clamped.Dy()))
	draw.Draw(dst, dst.Bounds(), src, clamped.Min, draw.Src)
	return dst
}

func stampDisc(img *image.RGBA, cx, cy int, col color.RGBA, radius int) {
	if radius < 1 {
		radius = 1
	}
	b := img.Bounds()
	r2 := radius * radius
	minX := max(b.Min.X, cx-radius)
	maxX := min(b.Max.X-1, cx+radius)
	minY := max(b.Min.Y, cy-radius)
	maxY := min(b.Max.Y-1, cy+radius)
	for y := minY; y <= maxY; y++ {
		dy := y - cy
		for x := minX; x <= maxX; x++ {
			dx := x - cx
			if dx*dx+dy*dy <= r2 {
				o := img.PixOffset(x, y)
				img.Pix[o] = col.R
				img.Pix[o+1] = col.G
				img.Pix[o+2] = col.B
				img.Pix[o+3] = col.A
			}
		}
	}
}

func drawBrushSegment(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA, radius int) {
	if img == nil {
		return
	}
	if radius < 1 {
		radius = 1
	}
	dx := float64(x1 - x0)
	dy := float64(y1 - y0)
	dist := math.Hypot(dx, dy)
	step := math.Max(1, float64(radius)*0.45)
	steps := int(math.Ceil(dist / step))
	if steps < 1 {
		stampDisc(img, x0, y0, col, radius)
		return
	}
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		px := int(math.Round(float64(x0) + dx*t))
		py := int(math.Round(float64(y0) + dy*t))
		stampDisc(img, px, py, col, radius)
	}
}

func distSqToSegment(px, py, x0, y0, x1, y1 int) float64 {
	dx := float64(x1 - x0)
	dy := float64(y1 - y0)
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		ex := float64(px - x0)
		ey := float64(py - y0)
		return ex*ex + ey*ey
	}
	t := ((float64(px-x0) * dx) + (float64(py-y0) * dy)) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	cx := float64(x0) + t*dx
	cy := float64(y0) + t*dy
	ex := float64(px) - cx
	ey := float64(py) - cy
	return ex*ex + ey*ey
}

// boxBlurRGBA applies a fast separable O(W*H) box blur of half-width k to src.
func boxBlurRGBA(src *image.RGBA, k int) *image.RGBA {
	if src == nil {
		return image.NewRGBA(image.Rectangle{})
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || k < 1 {
		dst := image.NewRGBA(image.Rect(0, 0, max(w, 0), max(h, 0)))
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
		return dst
	}
	tmp := image.NewRGBA(image.Rect(0, 0, w, h))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	diam := 2*k + 1

	// Horizontal pass: src -> tmp.
	for y := 0; y < h; y++ {
		var sr, sg, sb, sa int
		for dx := -k; dx <= k; dx++ {
			sx := min(max(dx, 0), w-1)
			o := src.PixOffset(b.Min.X+sx, b.Min.Y+y)
			sr += int(src.Pix[o])
			sg += int(src.Pix[o+1])
			sb += int(src.Pix[o+2])
			sa += int(src.Pix[o+3])
		}
		for x := 0; x < w; x++ {
			do := tmp.PixOffset(x, y)
			tmp.Pix[do] = uint8(sr / diam)
			tmp.Pix[do+1] = uint8(sg / diam)
			tmp.Pix[do+2] = uint8(sb / diam)
			tmp.Pix[do+3] = uint8(sa / diam)

			addX := min(x+k+1, w-1)
			remX := max(x-k, 0)
			ao := src.PixOffset(b.Min.X+addX, b.Min.Y+y)
			ro := src.PixOffset(b.Min.X+remX, b.Min.Y+y)
			sr += int(src.Pix[ao]) - int(src.Pix[ro])
			sg += int(src.Pix[ao+1]) - int(src.Pix[ro+1])
			sb += int(src.Pix[ao+2]) - int(src.Pix[ro+2])
			sa += int(src.Pix[ao+3]) - int(src.Pix[ro+3])
		}
	}

	// Vertical pass: tmp -> dst.
	for x := 0; x < w; x++ {
		var sr, sg, sb, sa int
		for dy := -k; dy <= k; dy++ {
			sy := min(max(dy, 0), h-1)
			o := tmp.PixOffset(x, sy)
			sr += int(tmp.Pix[o])
			sg += int(tmp.Pix[o+1])
			sb += int(tmp.Pix[o+2])
			sa += int(tmp.Pix[o+3])
		}
		for y := 0; y < h; y++ {
			do := dst.PixOffset(x, y)
			dst.Pix[do] = uint8(sr / diam)
			dst.Pix[do+1] = uint8(sg / diam)
			dst.Pix[do+2] = uint8(sb / diam)
			dst.Pix[do+3] = uint8(sa / diam)

			addY := min(y+k+1, h-1)
			remY := max(y-k, 0)
			ao := tmp.PixOffset(x, addY)
			ro := tmp.PixOffset(x, remY)
			sr += int(tmp.Pix[ao]) - int(tmp.Pix[ro])
			sg += int(tmp.Pix[ao+1]) - int(tmp.Pix[ro+1])
			sb += int(tmp.Pix[ao+2]) - int(tmp.Pix[ro+2])
			sa += int(tmp.Pix[ao+3]) - int(tmp.Pix[ro+3])
		}
	}
	return dst
}

// drawBlurSegment blurs pixels from src along the capsule (x0,y0)-(x1,y1) of
// the given brush radius and writes them into dst.
func drawBlurSegment(dst, src *image.RGBA, x0, y0, x1, y1, radius, blurRadius int) {
	if dst == nil {
		return
	}
	if src == nil {
		src = dst
	}
	if radius < 1 {
		radius = 1
	}
	if blurRadius < 2 {
		blurRadius = 2
	}
	b := dst.Bounds()
	minX := max(b.Min.X, min(x0, x1)-radius)
	maxX := min(b.Max.X-1, max(x0, x1)+radius)
	minY := max(b.Min.Y, min(y0, y1)-radius)
	maxY := min(b.Max.Y-1, max(y0, y1)+radius)
	if minX > maxX || minY > maxY {
		return
	}
	margin := blurRadius * 2
	workRect := image.Rect(
		max(b.Min.X, minX-margin),
		max(b.Min.Y, minY-margin),
		min(b.Max.X, maxX+1+margin),
		min(b.Max.Y, maxY+1+margin),
	)
	region := image.NewRGBA(image.Rect(0, 0, workRect.Dx(), workRect.Dy()))
	draw.Draw(region, region.Bounds(), src, workRect.Min, draw.Src)
	// Two box-blur passes approximate a smooth Gaussian blur while staying O(W*H).
	blurred := boxBlurRGBA(boxBlurRGBA(region, blurRadius), blurRadius)

	r2 := float64(radius * radius)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if distSqToSegment(x, y, x0, y0, x1, y1) <= r2 {
				so := blurred.PixOffset(x-workRect.Min.X, y-workRect.Min.Y)
				do := dst.PixOffset(x, y)
				copy(dst.Pix[do:do+4], blurred.Pix[so:so+4])
			}
		}
	}
}

// drawMosaicSegment pixelates pixels from src along the capsule (x0,y0)-(x1,y1)
// onto a fixed blockSize grid and writes them into dst.
func drawMosaicSegment(dst, src *image.RGBA, x0, y0, x1, y1, radius, blockSize int, cache map[image.Point]color.RGBA) {
	if dst == nil {
		return
	}
	if src == nil {
		src = dst
	}
	if radius < 1 {
		radius = 1
	}
	if blockSize < 2 {
		blockSize = 2
	}
	b := dst.Bounds()
	minX := max(b.Min.X, min(x0, x1)-radius)
	maxX := min(b.Max.X-1, max(x0, x1)+radius)
	minY := max(b.Min.Y, min(y0, y1)-radius)
	maxY := min(b.Max.Y-1, max(y0, y1)+radius)
	if minX > maxX || minY > maxY {
		return
	}
	r2 := float64(radius * radius)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			if distSqToSegment(x, y, x0, y0, x1, y1) > r2 {
				continue
			}
			cell := image.Point{X: (x - b.Min.X) / blockSize, Y: (y - b.Min.Y) / blockSize}
			col, ok := cache[cell]
			if !ok {
				cx0 := b.Min.X + cell.X*blockSize
				cy0 := b.Min.Y + cell.Y*blockSize
				cx1 := min(b.Max.X, cx0+blockSize)
				cy1 := min(b.Max.Y, cy0+blockSize)
				var sr, sg, sb, sa, n int
				for cy := cy0; cy < cy1; cy++ {
					for cx := cx0; cx < cx1; cx++ {
						o := src.PixOffset(cx, cy)
						sr += int(src.Pix[o])
						sg += int(src.Pix[o+1])
						sb += int(src.Pix[o+2])
						sa += int(src.Pix[o+3])
						n++
					}
				}
				if n > 0 {
					col = color.RGBA{
						R: uint8(sr / n),
						G: uint8(sg / n),
						B: uint8(sb / n),
						A: uint8(sa / n),
					}
				}
				if cache != nil {
					cache[cell] = col
				}
			}
			do := dst.PixOffset(x, y)
			dst.Pix[do] = col.R
			dst.Pix[do+1] = col.G
			dst.Pix[do+2] = col.B
			dst.Pix[do+3] = col.A
		}
	}
}

// fitImageRect computes the exact rendered rectangle (x, y, w, h) of an image
// drawn with core.Contain inside a stage of size (stageW, stageH) with pad.
func fitImageRect(stageW, stageH float32, imgW, imgH int, pad float32) (rx, ry, rw, rh float32) {
	availW := stageW - pad*2
	availH := stageH - pad*2
	if availW <= 0 || availH <= 0 || imgW <= 0 || imgH <= 0 {
		return pad, pad, 0, 0
	}
	scaleX := availW / float32(imgW)
	scaleY := availH / float32(imgH)
	scale := scaleX
	if scaleY < scale {
		scale = scaleY
	}
	rw = float32(imgW) * scale
	rh = float32(imgH) * scale
	rx = pad + (availW-rw)/2
	ry = pad + (availH-rh)/2
	return rx, ry, rw, rh
}

func stagePointToImagePixel(px, py, rx, ry, rw, rh float32, imgW, imgH int) (int, int) {
	if rw <= 0 || rh <= 0 || imgW <= 0 || imgH <= 0 {
		return 0, 0
	}
	fx := (px - rx) / rw
	fy := (py - ry) / rh
	if fx < 0 {
		fx = 0
	} else if fx > 1 {
		fx = 1
	}
	if fy < 0 {
		fy = 0
	} else if fy > 1 {
		fy = 1
	}
	ix := int(math.Round(float64(fx) * float64(imgW-1)))
	iy := int(math.Round(float64(fy) * float64(imgH-1)))
	return ix, iy
}

// unzoomStagePoint maps a stage-local pointer coordinate (sx, sy) back into
// unzoomed stage coordinates by inverting the center-anchored (scale, tx, ty)
// transform applied to the image container.
func unzoomStagePoint(sx, sy, stageW, stageH, scale, tx, ty float32) (ux, uy float32) {
	if scale <= 0 {
		scale = 1
	}
	cx := stageW / 2
	cy := stageH / 2
	ux = cx + (sx-cx-tx)/scale
	uy = cy + (sy-cy-ty)/scale
	return ux, uy
}
