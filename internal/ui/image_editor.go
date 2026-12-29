// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/mediacodec"
	"crychic/internal/theme"
)

type editorTool uint8

const (
	editorToolDraw editorTool = iota
	editorToolBlur
	editorToolMosaic
	editorToolCrop
)

type editorColorSwatch struct {
	label func(*core.Scope) string
	Hex   uint32
	RGBA  color.RGBA
}

var editorColorSwatches = []editorColorSwatch{
	{label: locales.EditorColorRed, Hex: 0xf38ba8, RGBA: color.RGBA{R: 0xf3, G: 0x8b, B: 0xa8, A: 0xff}},
	{label: locales.EditorColorYellow, Hex: 0xf9e2af, RGBA: color.RGBA{R: 0xf9, G: 0xe2, B: 0xaf, A: 0xff}},
	{label: locales.EditorColorGreen, Hex: 0xa6e3a1, RGBA: color.RGBA{R: 0xa6, G: 0xe3, B: 0xa1, A: 0xff}},
	{label: locales.EditorColorBlue, Hex: 0x89b4fa, RGBA: color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff}},
	{label: locales.EditorColorWhite, Hex: 0xffffff, RGBA: color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}},
	{label: locales.EditorColorBlack, Hex: 0x11111b, RGBA: color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}},
}

const (
	editorTileSize  = 64
	editorUndoLimit = 20
	editorUndoBytes = 64 << 20
)

type imageEditor struct {
	original, pixels *image.RGBA
	tool             editorTool
	color, brush     int
	version          uint64
	cropAnchor       image.Point
	crop             image.Rectangle
	stroke           *editorStroke
	history          []editorUndo
	undoBytes        int
	undoBudget       int
}

type editorStroke struct {
	last   image.Point
	mosaic map[image.Point]color.RGBA
}

// A stroke saves each touched tile once. A crop saves just the discarded
// strips. Rotations are reversible without storing any pixels.
type editorUndo struct {
	reset   bool
	inverse func(*image.RGBA) *image.RGBA
	canvas  image.Rectangle
	crop    image.Rectangle
	patches map[image.Point]*image.RGBA
	bytes   int
}

func newImageEditor(original *image.RGBA) imageEditor {
	if original.Bounds().Min != (image.Point{}) {
		original = cloneRGBA(original)
	}
	return imageEditor{
		original:   original,
		pixels:     original,
		tool:       editorToolDraw,
		brush:      1,
		undoBudget: editorUndoBytes,
	}
}

func (e *imageEditor) selectTool(tool editorTool) {
	e.tool = tool
	e.stroke = nil
	if tool != editorToolCrop {
		e.crop = image.Rectangle{}
	}
}

func (e *imageEditor) beginChange(step editorUndo) {
	e.crop = image.Rectangle{}
	e.stroke = nil
	if len(e.history) == editorUndoLimit {
		e.dropOldest()
	}
	e.version++
	// The viewer already owns the immutable first frame.
	step.reset = e.pixels == e.original
	e.history = append(e.history, step)
}

func (e *imageEditor) dropOldest() {
	e.undoBytes -= e.history[0].bytes
	e.history = slices.Delete(e.history, 0, 1)
}

func (e *imageEditor) capture(rect image.Rectangle) {
	if rect.Empty() || len(e.history) == 0 {
		return
	}
	step := &e.history[len(e.history)-1]
	if step.reset || step.patches[rect.Min] != nil {
		return
	}
	cost := rect.Dx() * rect.Dy() * 4
	// If even this change exceeds the budget, discard it as a whole.
	// A partial patch would leave earlier undo steps on the wrong canvas.
	for e.undoBytes+cost > e.undoBudget {
		e.dropOldest()
		if len(e.history) == 0 {
			return
		}
		step = &e.history[len(e.history)-1]
	}
	if step.patches == nil {
		step.patches = make(map[image.Point]*image.RGBA)
	}
	patch := image.NewRGBA(rect)
	draw.Draw(patch, rect, e.pixels, rect.Min, draw.Src)
	step.patches[rect.Min] = patch
	step.bytes += cost
	e.undoBytes += cost
}

func (e *imageEditor) undo() {
	if len(e.history) == 0 {
		return
	}
	last := len(e.history) - 1
	step := e.history[last]
	e.history = slices.Delete(e.history, last, last+1)
	e.undoBytes -= step.bytes
	e.version++
	e.stroke = nil
	e.crop = image.Rectangle{}
	switch {
	case step.reset:
		e.pixels = e.original
	case step.inverse != nil:
		e.pixels = step.inverse(e.pixels)
	case !step.crop.Empty():
		canvas := image.NewRGBA(step.canvas)
		draw.Draw(canvas, step.crop, e.pixels, e.pixels.Bounds().Min, draw.Src)
		e.pixels = canvas
	}
	for _, patch := range step.patches {
		draw.Draw(e.pixels, patch.Rect, patch, patch.Rect.Min, draw.Src)
	}
}

func (e *imageEditor) rotate(clockwise bool) {
	rotate, inverse := rotateRGBA90CW, rotateRGBA90CCW
	if !clockwise {
		rotate, inverse = inverse, rotate
	}
	e.beginChange(editorUndo{inverse: inverse})
	e.pixels = rotate(e.pixels)
}

func (e *imageEditor) applyCrop() {
	bounds := e.pixels.Bounds()
	crop := e.crop.Intersect(bounds)
	if crop.Dx() < 4 || crop.Dy() < 4 || crop == bounds {
		e.crop = image.Rectangle{}
		return
	}
	e.beginChange(editorUndo{canvas: bounds, crop: crop})
	e.capture(image.Rect(bounds.Min.X, bounds.Min.Y, bounds.Max.X, crop.Min.Y))
	e.capture(image.Rect(bounds.Min.X, crop.Max.Y, bounds.Max.X, bounds.Max.Y))
	e.capture(image.Rect(bounds.Min.X, crop.Min.Y, crop.Min.X, crop.Max.Y))
	e.capture(image.Rect(crop.Max.X, crop.Min.Y, bounds.Max.X, crop.Max.Y))
	e.pixels = cropRGBA(e.pixels, crop)
}

func (e *imageEditor) beginStroke(at image.Point) {
	e.beginChange(editorUndo{})
	if e.pixels == e.original {
		e.pixels = cloneRGBA(e.original)
	}
	e.stroke = &editorStroke{last: at}
	if e.tool == editorToolMosaic {
		e.stroke.mosaic = make(map[image.Point]color.RGBA)
	}
	e.extendStroke(at)
}

func (e *imageEditor) extendStroke(to image.Point) {
	if e.stroke == nil {
		return
	}
	e.version++
	from := e.stroke.last
	e.stroke.last = to
	size := e.pixels.Bounds().Size()
	scale := max(0.6, float64(max(size.X, size.Y))/800)
	radius := max(2, int(math.Round(editorBrushSizes[e.brush].radius*scale)))
	if e.tool != editorToolDraw {
		radius = max(6, radius*3)
	}
	area := image.Rect(from.X, from.Y, to.X, to.Y).Inset(-radius)
	area.Max = area.Max.Add(image.Pt(1, 1))
	area = area.Intersect(e.pixels.Bounds())
	// Skip the empty corners of a long diagonal gesture.
	reach := float64(radius+1) + math.Sqrt2*editorTileSize/2
	for y := area.Min.Y / editorTileSize * editorTileSize; y < area.Max.Y; y += editorTileSize {
		for x := area.Min.X / editorTileSize * editorTileSize; x < area.Max.X; x += editorTileSize {
			if distSqToSegment(x+editorTileSize/2, y+editorTileSize/2, from.X, from.Y, to.X, to.Y) <= reach*reach {
				e.capture(image.Rect(x, y, x+editorTileSize, y+editorTileSize).Intersect(e.pixels.Bounds()))
			}
		}
	}
	switch e.tool {
	case editorToolDraw:
		drawBrushSegment(e.pixels, from.X, from.Y, to.X, to.Y, editorColorSwatches[e.color].RGBA, radius)
	case editorToolBlur:
		kernel := min(28, max(3, radius/2))
		src := e.blurSource(area.Inset(-2 * kernel))
		drawBlurSegment(e.pixels, src, from.X, from.Y, to.X, to.Y, radius, kernel)
	case editorToolMosaic:
		// A cell's average is cached before the first write to that cell.
		drawMosaicSegment(e.pixels, e.pixels, from.X, from.Y, to.X, to.Y, radius, max(4, radius/2), e.stroke.mosaic)
	}
}

// Restore the pre-stroke pixels under the kernel so overlapping segments
// don't repeatedly blur the same pixels.
func (e *imageEditor) blurSource(area image.Rectangle) *image.RGBA {
	if len(e.history) == 0 {
		return e.pixels
	}
	step := &e.history[len(e.history)-1]
	if step.reset {
		return e.original
	}
	area = area.Intersect(e.pixels.Bounds())
	src := image.NewRGBA(area)
	draw.Draw(src, area, e.pixels, area.Min, draw.Src)
	for _, patch := range step.patches {
		if patch.Rect.Overlaps(area) {
			draw.Draw(src, patch.Rect, patch, patch.Rect.Min, draw.Src)
		}
	}
	return src
}

func (e imageEditor) editedTarget(t *lightboxTarget, mime string, size int64) *lightboxTarget {
	ext := mediacodec.ExtFor(mime)
	name := t.Filename
	if name == "" {
		name = "edited-image" + ext
	} else if old := filepath.Ext(name); strings.ToLower(old) != ext {
		name = strings.TrimSuffix(name, old) + ext
	}
	bounds := e.pixels.Bounds()
	return &lightboxTarget{
		RoomID: t.RoomID, UploadID: t.UploadID, ReadOnly: t.ReadOnly,
		Gallery: t.Gallery, GalleryIndex: t.GalleryIndex, IsSticker: t.IsSticker,
		Filename: name, MIME: mime, Size: size, Width: bounds.Dx(), Height: bounds.Dy(),
	}
}

func (e imageEditor) export(t *lightboxTarget) (*lightboxTarget, error) {
	data, mime, err := mediacodec.Encode(e.pixels, mediacodec.PurposeEdited)
	if err != nil {
		return nil, err
	}
	next := e.editedTarget(t, mime, int64(len(data)))
	next.Data = data
	next.DataKey = fmt.Sprintf("edited-%d", e.version)
	return next, nil
}

var editorTools = []struct {
	tool  editorTool
	icon  func() *core.SVG
	label func(*core.Scope) string
}{
	{editorToolDraw, lucide.Pencil, locales.EditorToolDraw},
	{editorToolBlur, lucide.Droplet, locales.EditorToolBlur},
	{editorToolMosaic, lucide.Grid3x3, locales.EditorToolMosaic},
	{editorToolCrop, lucide.Crop, locales.EditorToolCrop},
}

var editorBrushSizes = []struct {
	label  func(*core.Scope) string
	dot    core.Points
	radius float64
}{
	{locales.EditorBrushSmall, 5, 3},
	{locales.EditorBrushMedium, 8, 7},
	{locales.EditorBrushLarge, 12, 14},
}

func (a *App) imageEditorToolbar(cx *core.Scope, editor *core.Signal[imageEditor]) core.Node {
	apply := func(change func(*imageEditor)) func() {
		return func() {
			e := editor.GetUntracked()
			if e.pixels != nil {
				change(&e)
				editor.Set(e)
			}
		}
	}
	press := func(change func(*imageEditor)) func(core.PressEvent) {
		onPress := apply(change)
		return func(core.PressEvent) { onPress() }
	}
	var buttons, swatches, brushes core.Group
	for _, spec := range editorTools {
		label := func() string { return spec.label(cx) }
		buttons = append(buttons, core.View{
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Selected:  func() bool { return editor.Get().tool == spec.tool },
			OnPress:   press(func(e *imageEditor) { e.selectTool(spec.tool) }),
			Style: core.Style{
				Height:       core.Pt(uiPt(30)),
				Padding:      edgesXY(uiPt(10), 0),
				CornerRadius: uiPt(7),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(6),
				Color:        theme.ColorTextSecondary,
				Cursor:       core.CursorPointer,
				Selected:     &core.Style{Background: theme.ColorActive, Color: theme.ColorText},
				Hover:        &core.Style{Background: theme.ColorHover},
			},
			Children: []core.Node{
				core.Icon{SVG: spec.icon(), Style: core.Style{FontSize: uiPt(14)}},
				core.Text{ContentFunc: label, Style: core.Style{FontSize: uiPt(12.5), FontWeight: core.FontWeightMedium}},
			},
		})
	}
	for index, swatch := range editorColorSwatches {
		swatches = append(swatches, core.View{
			LabelFunc: func() string { return locales.ModalColorLabel(cx, swatch.label(cx)) },
			Tooltip:   a.tooltipFunc(func() string { return swatch.label(cx) }),
			Selected:  func() bool { return editor.Get().color == index },
			OnPress:   press(func(e *imageEditor) { e.color = index }),
			Style: core.Style{
				Width:        core.Pt(uiPt(20)),
				Height:       core.Pt(uiPt(20)),
				CornerRadius: uiPt(999),
				Background:   core.RGB(swatch.Hex),
				BorderWidth:  1,
				BorderColor:  theme.ColorBorder,
				Cursor:       core.CursorPointer,
				Selected:     &core.Style{BorderWidth: uiPt(2), BorderColor: theme.ColorText},
			},
		})
	}
	for index, brush := range editorBrushSizes {
		label := func() string { return brush.label(cx) }
		dot := core.Pt(uiPt(brush.dot))
		brushes = append(brushes, core.View{
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Selected:  func() bool { return editor.Get().brush == index },
			OnPress:   press(func(e *imageEditor) { e.brush = index }),
			Style: core.Style{
				Width:          core.Pt(uiPt(24)),
				Height:         core.Pt(uiPt(24)),
				CornerRadius:   uiPt(999),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Selected:       &core.Style{Background: theme.ColorActive},
				Hover:          &core.Style{Background: theme.ColorHover},
			},
			Children: []core.Node{core.View{Style: core.Style{
				Width: dot, Height: dot, CornerRadius: uiPt(999), Background: theme.ColorText,
			}}},
		})
	}
	group := func(when func() bool, children core.Group) core.Node {
		return core.Show{
			When: when,
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), Margin: core.Edges{Left: uiPt(6)}},
					Children: children,
				}
			},
		}
	}
	return core.View{
		TestID: "image-editor-toolbar",
		Style: core.Style{
			Direction:   core.Row,
			Wrap:        core.Wrap,
			AlignItems:  core.AlignCenter,
			Padding:     edgesXY(uiPt(12), uiPt(8)),
			Gap:         uiPt(6),
			Background:  theme.ColorSidebar,
			Borders:     core.Edges{Bottom: 1},
			BorderColor: theme.ColorHairline,
		},
		Children: []core.Node{
			buttons,
			a.adwIconButtonFunc(cx, lucide.RotateCcw, func() string { return locales.EditorRotateLeft(cx) }, nil, apply(func(e *imageEditor) { e.rotate(false) })),
			a.adwIconButtonFunc(cx, lucide.RotateCw, func() string { return locales.EditorRotateRight(cx) }, nil, apply(func(e *imageEditor) { e.rotate(true) })),
			core.Show{
				When: func() bool { return len(editor.Get().history) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return a.adwIconButtonFunc(cx, lucide.Undo2, func() string { return locales.EditorUndo(cx) }, nil, apply((*imageEditor).undo))
				},
			},
			group(func() bool { return editor.Get().tool == editorToolDraw }, swatches),
			group(func() bool { return editor.Get().tool != editorToolCrop }, brushes),
			group(func() bool { return !editor.Get().crop.Empty() }, core.Group{
				a.adwCompactButton(cx, func() string { return locales.EditorApplyCrop(cx) }, adwButtonSuggested, apply((*imageEditor).applyCrop)),
				a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonRegular, apply(func(e *imageEditor) { e.crop = image.Rectangle{} })),
			}),
		},
	}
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
	region, _ := src.SubImage(workRect).(*image.RGBA)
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

func lightboxPadding(fullscreen bool) core.Points {
	if fullscreen {
		return 0
	}
	return uiPt(lightboxStagePad)
}

type imageDisplay struct {
	frame core.Bounds
	size  image.Point
}

func lightboxDisplay(stage core.Size, size image.Point, fullscreen bool) imageDisplay {
	box := insetBounds(core.Bounds{Size: stage}, lightboxPadding(fullscreen))
	return imageDisplay{frame: containBounds(size.X, size.Y, box), size: size}
}

// Crop edges may reach the exclusive maximum; brushes address actual pixels.
func (d imageDisplay) imagePoint(p core.Point, crop bool) image.Point {
	coord := func(offset, extent core.Points, pixels int) int {
		fraction := float64(min(max(offset/extent, 0), 1))
		if crop {
			return int(math.Round(fraction * float64(pixels)))
		}
		return min(int(fraction*float64(pixels)), pixels-1)
	}
	return image.Pt(
		coord(p.X-d.frame.Origin.X, d.frame.Size.Width, d.size.X),
		coord(p.Y-d.frame.Origin.Y, d.frame.Size.Height, d.size.Y),
	)
}

func (d imageDisplay) cropFrame(r image.Rectangle) core.Bounds {
	if r.Empty() || d.frame.Size.Width <= 0 {
		return core.Bounds{}
	}
	sx := d.frame.Size.Width / core.Points(d.size.X)
	sy := d.frame.Size.Height / core.Points(d.size.Y)
	return core.Bounds{
		Origin: core.Point{X: d.frame.Origin.X + core.Points(r.Min.X)*sx, Y: d.frame.Origin.Y + core.Points(r.Min.Y)*sy},
		Size:   core.Size{Width: core.Points(r.Dx()) * sx, Height: core.Points(r.Dy()) * sy},
	}
}

func (e *imageEditor) pan(phase core.GesturePhase, point core.Point, display imageDisplay) {
	if display.frame.Size.Width <= 0 || display.frame.Size.Height <= 0 {
		return
	}
	at := display.imagePoint(point, e.tool == editorToolCrop)
	if e.tool == editorToolCrop {
		switch phase {
		case core.GestureBegan:
			e.cropAnchor, e.crop = at, image.Rectangle{}
		case core.GestureChanged, core.GestureEnded:
			e.crop = image.Rectangle{Min: e.cropAnchor, Max: at}.Canon()
		case core.GestureCancelled:
			e.crop = image.Rectangle{}
		}
		return
	}
	switch phase {
	case core.GestureBegan:
		e.beginStroke(at)
	case core.GestureChanged, core.GestureEnded:
		e.extendStroke(at)
		if phase == core.GestureEnded {
			e.stroke = nil
		}
	case core.GestureCancelled:
		e.stroke = nil
	}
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
