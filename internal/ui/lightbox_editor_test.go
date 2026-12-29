// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestLightboxEditedTargetDetails(t *testing.T) {
	original := &lightboxTarget{
		MXC: "mxc://example.org/photo", EventID: "$original", Filename: "photo.jpg", MIME: "image/jpeg",
		Width: 40, Height: 20, Size: 12345,
	}
	e := newImageEditor(image.NewRGBA(image.Rect(0, 0, 40, 20)))
	e.rotate(true)
	e.crop = image.Rect(2, 3, 16, 34)
	e.applyCrop()
	next, err := e.export(original)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(next.Data))
	if err != nil {
		t.Fatal(err)
	}
	if next.Width != 14 || next.Height != 31 || next.Size != int64(len(next.Data)) || next.MXC != "" || next.EventID != "" {
		t.Fatalf("edited target: %dx%d, %d bytes, MXC %q, event %q", next.Width, next.Height, next.Size, next.MXC, next.EventID)
	}
	want := mediaDetails{Name: "photo.png", Width: cfg.Width, Height: cfg.Height, Size: next.Size, Format: "PNG"}
	if got := lightboxMediaDetails(next); got != want {
		t.Fatalf("details = %+v, want %+v", got, want)
	}
	upload := e.editedTarget(&lightboxTarget{UploadID: 7, Filename: "photo.jpg"}, next.MIME, next.Size)
	upload.LocalPath = "photo.png"
	if got := lightboxMediaDetails(upload); upload.UploadID != 7 || got != want {
		t.Fatalf("upload %d details = %+v, want %+v", upload.UploadID, got, want)
	}
}

func TestLightboxPreviewCannotStartEdit(t *testing.T) {
	for _, target := range []*lightboxTarget{{MXC: "mxc://example.org/photo"}, {LocalPath: "pending.png", UploadID: 7}} {
		m := resolveLightboxMedia(target)
		m.preview = image.NewRGBA(image.Rect(0, 0, 8, 8))
		if shown, _ := m.pixels(); shown != m.preview || m.editable() {
			t.Fatal("thumbnail must be visible but never editable")
		}
		m.original = image.NewRGBA(image.Rect(0, 0, 80, 80))
		m.loading = true
		if m.editable() {
			t.Fatal("accepted a retained frame while refreshing")
		}
		m.loading = false
		if shown, _ := m.pixels(); shown != m.original || !m.editable() {
			t.Fatal("loaded original must replace the thumbnail and allow editing")
		}
	}
}

func TestLightboxScaledEditorCoordinates(t *testing.T) {
	resetUIScale(t)
	setEffectiveUIScale(1.5)
	stage := core.Size{Width: 436, Height: 336}
	d := lightboxDisplay(stage, image.Pt(200, 100), false)
	want := core.Bounds{Origin: core.Point{X: 18, Y: 68}, Size: core.Size{Width: 400, Height: 200}}
	if d.frame != want {
		t.Fatalf("rendered frame = %+v, want %+v", d.frame, want)
	}
	e := newImageEditor(image.NewRGBA(image.Rect(0, 0, 200, 100)))
	// First pixel center, transformed around the stage center at 2x with a pan.
	x, y := unzoomStagePoint(20, 80, 436, 336, 2, 200, 110)
	e.pan(core.GestureBegan, core.Point{X: core.Points(x), Y: core.Points(y)}, d)
	if e.stroke.last != (image.Point{}) {
		t.Fatalf("brush touched %v, want (0,0)", e.stroke.last)
	}
	e.selectTool(editorToolCrop)
	e.pan(core.GestureBegan, core.Point{X: 418, Y: 268}, d)
	e.pan(core.GestureEnded, core.Point{X: 118, Y: 88}, d)
	if e.crop != image.Rect(50, 10, 200, 100) || d.cropFrame(e.crop).Origin != (core.Point{X: 118, Y: 88}) {
		t.Fatalf("crop = %v, overlay = %+v", e.crop, d.cropFrame(e.crop))
	}
	if full := lightboxDisplay(stage, image.Pt(200, 100), true); full.frame.Origin.X != 0 || full.frame.Size.Width != stage.Width {
		t.Fatalf("fullscreen retained padding: %+v", full.frame)
	}
}

func TestLightboxIncrementalUndo(t *testing.T) {
	original := image.NewRGBA(image.Rect(0, 0, 270, 143))
	for y := range original.Rect.Dy() {
		for x := range original.Rect.Dx() {
			original.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8((x + y) % 2 * 255), A: 255})
		}
	}
	e := newImageEditor(original)
	var before []*image.RGBA
	save := func() { before = append(before, cloneRGBA(e.pixels)) }
	for _, tool := range []editorTool{editorToolDraw, editorToolBlur, editorToolMosaic, editorToolDraw} {
		save()
		e.selectTool(tool)
		e.beginStroke(image.Pt(3, 6))
		e.extendStroke(image.Pt(265, 140))
		e.extendStroke(image.Pt(24, 35))
	}
	save()
	e.rotate(false)
	save()
	e.crop = image.Rect(8, 7, 140, 246)
	e.applyCrop()
	save()
	e.beginStroke(image.Pt(65, 32))
	for i := len(before) - 1; i >= 0; i-- {
		e.undo()
		if e.pixels.Rect != before[i].Rect || !bytes.Equal(e.pixels.Pix, before[i].Pix) {
			t.Fatalf("undo step %d did not restore all pixels", i)
		}
	}
	if e.pixels != original || e.undoBytes != 0 || len(e.history) != 0 {
		t.Fatal("undo did not return to the immutable original and release its patches")
	}
}

func TestLightboxUndoBudget(t *testing.T) {
	const tileBytes = 4 * editorTileSize * editorTileSize
	e := newImageEditor(image.NewRGBA(image.Rect(0, 0, 512, 512)))
	if e.undoBudget > 64<<20 {
		t.Fatalf("undo budget = %d bytes", e.undoBudget)
	}
	e.undoBudget = 2 * tileBytes
	for i := range 4 {
		e.beginStroke(image.Pt(i*editorTileSize+16, 16))
		e.extendStroke(image.Pt(i*editorTileSize+32, 32))
	}
	if len(e.history) != 2 || e.undoBytes != e.undoBudget {
		t.Fatalf("retained %d steps, %d bytes; want two tiles", len(e.history), e.undoBytes)
	}
	for _, step := range e.history {
		if len(step.patches) != 1 || step.bytes != tileBytes {
			t.Fatalf("small stroke stored %d patches, %d bytes", len(step.patches), step.bytes)
		}
	}
	e.undo()
	e.undo()
	if e.pixels.RGBAAt(80, 16).A == 0 || e.pixels.RGBAAt(144, 16).A != 0 || e.undoBytes != 0 {
		t.Fatal("eviction did not preserve the two newest complete undo steps")
	}
	e.beginStroke(image.Pt(20, 20))
	e.extendStroke(image.Pt(400, 20))
	if len(e.history) != 0 || e.undoBytes != 0 {
		t.Fatal("oversized stroke left a partial undo step")
	}
}
