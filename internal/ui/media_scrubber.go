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

// mediaScrubRailSpec configures how drawMediaScrubRail renders a linear media
// progress bar (used by both the video player and rail-fallback audio cards).
type mediaScrubRailSpec struct {
	PlayedFrac   float32
	BufferedFrac float32
	HoverFrac    float32
	Scrubbing    bool
	ShowThumb    bool
	SurfaceBG    core.Color
	Roles        theme.Roles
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

// drawMediaScrubRail draws a unified linear progress rail with optional
// buffered span, hover preview highlight, track emphasis on hover/drag, and a
// circular thumb separated from the track by SurfaceBG.
func drawMediaScrubRail(d *core.Drawing, w, h float32, spec mediaScrubRailSpec) {
	if w <= 0 || h <= 0 {
		return
	}
	pr := spec.Roles
	playedFrac := clampFrac(spec.PlayedFrac)
	playedX := playedFrac * w
	hovering := spec.HoverFrac >= 0 && !spec.Scrubbing
	var hoverX float32
	if hovering {
		hoverX = clampFrac(spec.HoverFrac) * w
	}

	railH := mediaRailRestHeight
	if hovering || spec.Scrubbing {
		railH = mediaRailActiveHeight
	}
	railH = min(railH, h)
	railY := (h - railH) / 2
	railR := railH / 2

	unplayed := pr.FillStrong
	played := pr.Accent

	fillRail := func(color core.Color) {
		d.SetFillColor(color).BeginPath().RoundRect(0, railY, w, railH, railR).Fill()
	}
	fillClipped := func(x0, x1 float32, color core.Color) {
		if x1 <= x0 {
			return
		}
		d.Save()
		d.BeginPath().Rect(x0, 0, x1-x0, h).Clip()
		fillRail(color)
		d.Restore()
	}

	// Base unplayed rail.
	fillRail(unplayed)

	// Buffered range ahead of playback.
	if spec.BufferedFrac > 0 {
		bufX := clampFrac(spec.BufferedFrac) * w
		if bufX > playedX {
			fillClipped(playedX, bufX, nsui.Mix(unplayed, pr.TextSubtle, 0.34))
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

	// Subtle vertical hover guide mark on the rail.
	if hovering {
		const markW float32 = 1.5
		mx := min(max(hoverX-markW/2, 0), max(w-markW, 0))
		mh := min(railH+4, h)
		d.SetFillColor(nsui.Mix(pr.TextMuted, played, 0.45)).BeginPath().
			RoundRect(mx, (h-mh)/2, markW, mh, markW/2).Fill()
	}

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
	d.SetFillColor(played).BeginPath().Arc(cx, cy, r, 0, 2*math.Pi, false).Fill()
}
