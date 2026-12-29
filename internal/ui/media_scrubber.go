// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/theme"
)

const (
	// mediaScrubDragThreshold distinguishes a click-to-seek from a drag scrub.
	mediaScrubDragThreshold float32 = 3
	mediaRailRestHeight     float32 = 4
	mediaRailActiveHeight   float32 = 5.5
	mediaPlayheadWidth      float32 = 2
)

type mediaScrubPoint struct {
	key    string
	frac   float64
	active bool
}

// A row key ties both previews and the eventual seek to the message that
// received the pointer, even when a list cell is reused during a drag.
type mediaScrubBar struct {
	testID      string
	style       func() core.Style
	rowKey      func() string
	drag, hover *core.Signal[mediaScrubPoint]

	canStart func() bool
	onHover  func()
	onStart  func()
	onMove   func(float64)
	onCommit func(frac float64, dragged bool)
	onCancel func()

	rail    func() mediaScrubRailSpec
	draw    func(*core.Drawing, float32, float32, mediaScrubRailSpec)
	overlay func(core.LayoutBox, func() float64) core.Node
}

func newMediaScrubBar(cx *core.Scope, testID string, rowKey func() string) *mediaScrubBar {
	return &mediaScrubBar{
		testID: testID,
		rowKey: rowKey,
		drag:   core.NewSignal(cx, mediaScrubPoint{}),
		hover:  core.NewSignal(cx, mediaScrubPoint{}),
		draw:   drawMediaScrubRail,
	}
}

func (bar *mediaScrubBar) current(point mediaScrubPoint) bool {
	return point.active && (bar.rowKey == nil || point.key == bar.rowKey())
}

// preview returns -1 outside the bar. A captured drag takes precedence over hover.
func (bar *mediaScrubBar) preview() (frac float64, dragging bool) {
	if point := bar.drag.Get(); bar.current(point) {
		return point.frac, true
	}
	if point := bar.hover.Get(); bar.current(point) {
		return point.frac, false
	}
	return -1, false
}

func (bar *mediaScrubBar) drawCanvas(d *core.Drawing, size core.Size) {
	spec := bar.rail()
	frac, dragging := bar.preview()
	spec.HoverFrac = float32(frac)
	if dragging {
		spec.PlayedFrac, spec.HoverFrac = float32(frac), -1
		spec.Scrubbing, spec.ShowThumb = true, true
	}
	bar.draw(d, float32(size.Width), float32(size.Height), spec)
}

func (bar *mediaScrubBar) Render(*core.Scope) core.Node {
	return core.LayoutBuilder{StyleFunc: bar.style, Build: bar.build}
}

func (bar *mediaScrubBar) build(_ *core.Scope, box core.LayoutBox) core.Node {
	var startX core.Points
	var dragged bool
	// A missing width on release lets an audio card fall back to toggling playback.
	fracAt := func(x core.Points) float64 {
		if width := box.Width(); width > 0 {
			return min(max(float64(x)/float64(width), 0), 1)
		}
		return -1
	}
	pointAt := func(x core.Points) mediaScrubPoint {
		point := mediaScrubPoint{active: true, frac: max(0, fracAt(x))}
		if bar.rowKey != nil {
			point.key = bar.rowKey()
			point.active = point.key != ""
		}
		return point
	}
	move := func(e core.ResponderEvent) float64 {
		dx := e.Gesture.Delta.X
		dragged = dragged || float32(math.Abs(float64(dx))) >= mediaScrubDragThreshold
		return fracAt(startX + dx)
	}
	cancel := func() {
		bar.drag.Set(mediaScrubPoint{})
		if bar.onCancel != nil {
			bar.onCancel()
		}
	}

	children := []core.Node{core.Canvas{
		Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
		Draw:  bar.drawCanvas,
	}}
	if bar.overlay != nil {
		frac := func() float64 { f, _ := bar.preview(); return f }
		children = append(children, core.Show{
			When: func() bool { return box.Width() > 0 && frac() >= 0 && (bar.canStart == nil || bar.canStart()) },
			Then: func(*core.Scope) core.Node { return bar.overlay(box, frac) },
		})
	}
	return core.View{
		TestID:   bar.testID,
		Style:    core.Style{Width: core.Pct(100), Height: core.Pct(100), Position: core.Relative, Cursor: core.CursorPointer},
		Children: children,
		OnMouseMove: func(e core.MouseEvent) {
			if bar.onHover != nil {
				bar.onHover()
			}
			if box.Width() > 0 {
				bar.hover.Set(pointAt(e.Position.X))
			}
		},
		OnMouseLeave: func(core.MouseEvent) { bar.hover.Set(mediaScrubPoint{}) },
		Responder: &core.Responder{
			Keep: true,
			Claims: []core.TouchClaim{{Ask: func(core.ResponderEvent) bool {
				return (bar.canStart == nil || bar.canStart()) && (bar.rowKey == nil || bar.rowKey() != "")
			}}},
			OnGrant: func(e core.ResponderEvent) {
				startX, dragged = e.Position.X, false
				bar.drag.Set(pointAt(startX))
				bar.onStart()
			},
			OnMove: func(e core.ResponderEvent) {
				point := bar.drag.GetUntracked()
				if !bar.current(point) {
					cancel()
					return
				}
				point.frac = max(0, move(e))
				bar.drag.Set(point)
				if bar.onMove != nil {
					bar.onMove(point.frac)
				}
			},
			OnRelease: func(e core.ResponderEvent) {
				if !bar.current(bar.drag.GetUntracked()) {
					cancel()
					return
				}
				frac := move(e)
				bar.drag.Set(mediaScrubPoint{})
				bar.onCommit(frac, dragged)
			},
			OnTerminate: func(core.ResponderEvent) { cancel() },
		},
	}
}

// mediaScrubRailSpec describes the progress shared by linear rails and waveforms.
type mediaScrubRailSpec struct {
	PlayedFrac   float32
	BufferedFrac float32
	HoverFrac    float32
	Scrubbing    bool
	ShowThumb    bool
	SurfaceBG    core.Color
	Roles        theme.Roles
}

func mediaIconButtonStyle(size, radius core.Points) core.Style {
	return core.Style{
		Width:          core.Pt(uiPt(size)),
		Height:         core.Pt(uiPt(size)),
		CornerRadius:   uiPt(radius),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		Transition:     motionTransitionBg(),
	}
}

// mediaOverlaySurfaceStyle returns the Adwaita matte floating surface used by
// media badges, buffering pills, and video HUD overlays.
func (a *App) mediaOverlaySurfaceStyle(radius core.Points) core.Style {
	p := a.roles()
	return core.Style{
		CornerRadius: radius,
		Background:   p.Popover,
		BorderWidth:  1,
		BorderColor:  p.Border,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(10), Color: p.Shadow}},
	}
}

// mediaProgressBadge wraps a ProgressRing in the same circular matte surface as
// the lightbox's original-image progress indicator.
func (a *App) mediaProgressBadge(value func() float32, indeterminate func() bool) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			st := a.mediaOverlaySurfaceStyle(uiPt(999))
			st.Width = core.Pt(uiPt(44))
			st.Height = core.Pt(uiPt(44))
			st.AlignItems = core.AlignCenter
			st.JustifyContent = core.JustifyCenter
			return st
		},
		Children: []core.Node{
			nsui.ProgressRing{
				Value:         value,
				Indeterminate: indeterminate,
				Size:          uiPt(24),
				LineWidth:     uiPt(2.5),
				Tint:          func() core.Color { return a.roles().Accent },
			},
		},
	}
}

// clampFrac clamps a normalized progress fraction into [0, 1].
func clampFrac(v float32) float32 {
	return min(max(v, 0), 1)
}

func (spec mediaScrubRailSpec) hovering() bool {
	return spec.HoverFrac >= 0 && !spec.Scrubbing
}

// Clip the same played, buffered and preview spans to either a rail or a
// waveform. The returned playhead position aligns the thumb with the fill.
func (spec mediaScrubRailSpec) drawTrack(d *core.Drawing, w, h, markHeight float32, unplayed core.Color, fill func(core.Color)) float32 {
	played := spec.Roles.Accent
	playedX := clampFrac(spec.PlayedFrac) * w
	hoverX := clampFrac(spec.HoverFrac) * w
	hovering := spec.hovering()
	fillClipped := func(x0, x1 float32, color core.Color) {
		if x1 <= x0 {
			return
		}
		d.Save()
		d.BeginPath().Rect(x0, 0, x1-x0, h).Clip()
		fill(color)
		d.Restore()
	}
	fill(unplayed)
	// Buffered range ahead of playback.
	if spec.BufferedFrac > 0 {
		bufX := clampFrac(spec.BufferedFrac) * w
		if bufX > playedX {
			fillClipped(playedX, bufX, nsui.Mix(unplayed, spec.Roles.TextSubtle, 0.34))
		}
	}

	// Played and hover-preview segments.
	switch {
	case hovering && hoverX < playedX:
		fillClipped(0, hoverX, played)
		fillClipped(hoverX, playedX, nsui.Mix(unplayed, played, 0.54))
	case hovering && hoverX > playedX:
		fillClipped(0, playedX, played)
		fillClipped(playedX, hoverX, nsui.Mix(unplayed, played, 0.36))
	default:
		fillClipped(0, playedX, played)
	}

	if hovering {
		const markW float32 = 1.5
		mx := min(max(hoverX-markW/2, 0), max(w-markW, 0))
		d.SetFillColor(nsui.Mix(spec.Roles.TextMuted, played, 0.45)).BeginPath().
			RoundRect(mx, (h-markHeight)/2, markW, markHeight, markW/2).Fill()
	}
	return playedX
}

// drawMediaScrubRail draws a unified linear progress rail with optional
// buffered span, hover preview highlight, track emphasis on hover/drag, and a
// circular thumb separated from the track by SurfaceBG.
func drawMediaScrubRail(d *core.Drawing, w, h float32, spec mediaScrubRailSpec) {
	if w <= 0 || h <= 0 {
		return
	}
	pr := spec.Roles
	hovering := spec.hovering()
	railH := mediaRailRestHeight
	if hovering || spec.Scrubbing {
		railH = mediaRailActiveHeight
	}
	railH = min(railH, h)
	railY := (h - railH) / 2
	railR := railH / 2
	playedX := spec.drawTrack(d, w, h, min(railH+4, h), pr.FillStrong, func(color core.Color) {
		d.SetFillColor(color).BeginPath().RoundRect(0, railY, w, railH, railR).Fill()
	})

	if !spec.ShowThumb && !hovering && !spec.Scrubbing {
		return
	}
	r := float32(4.5)
	if hovering {
		r = 5.5
	}
	if spec.Scrubbing {
		r = 6.5
	}
	cx := min(max(playedX, r), max(w-r, r))
	cy := h / 2
	halo := spec.SurfaceBG
	if halo == 0 {
		halo = pr.Popover
	}
	d.SetFillColor(halo).BeginPath().Arc(cx, cy, r+1.5, 0, 2*math.Pi, false).Fill()
	d.SetFillColor(pr.Accent).BeginPath().Arc(cx, cy, r, 0, 2*math.Pi, false).Fill()
}
