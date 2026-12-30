// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"image"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/theme"
)

const (
	lightboxStagePad = core.Points(12)
	lightboxZoomStep = 1.35
)

type lightboxZone uint8

const (
	lightboxHidden lightboxZone = iota
	lightboxAll
	lightboxLeft
	lightboxRight
	lightboxTop
)

const (
	lightboxHintDuration = 1500 * time.Millisecond
	lightboxLeaveDelay   = 250 * time.Millisecond
)

type lightboxChrome struct {
	zone     *core.Signal[lightboxZone]
	hide     *scopeTimer
	navigate func(forward bool)
}

func newLightboxChrome(cx *core.Scope, navigate func(bool)) *lightboxChrome {
	return &lightboxChrome{zone: core.NewSignal(cx, lightboxAll), hide: newScopeTimer(cx), navigate: navigate}
}

func (c *lightboxChrome) visible(zone lightboxZone) bool {
	shown := c.zone.Get()
	return shown == lightboxAll || shown == zone
}

func (c *lightboxChrome) show(zone lightboxZone) {
	c.hide.Cancel()
	c.zone.Set(zone)
}

func (c *lightboxChrome) clear() { c.show(lightboxHidden) }

func (c *lightboxChrome) leave() {
	if c.zone.GetUntracked() != lightboxHidden && !c.hide.Active() {
		c.hide.After(lightboxLeaveDelay, c.clear)
	}
}

func (c *lightboxChrome) stage(cx *core.Scope, box core.LayoutBox, fullscreen func() bool, children ...core.Node) core.Node {
	core.Watch(cx, fullscreen, func(bool) {
		c.show(lightboxAll)
		c.hide.After(lightboxHintDuration, c.clear)
	})
	return core.View{
		TestID: "lightbox-stage",
		Style:  fillBox,
		OnMouseMove: func(ev core.MouseEvent) {
			if ev.PressedButton != core.MouseButtonNone {
				return
			}
			width := box.Width()
			edge := min(uiPt(72), width/4)
			switch {
			case fullscreen() && ev.Position.Y < uiPt(56):
				c.show(lightboxTop)
			case ev.Position.X < edge:
				c.show(lightboxLeft)
			case ev.Position.X > width-edge:
				c.show(lightboxRight)
			default:
				c.leave()
			}
		},
		OnMouseLeave: func(core.MouseEvent) { c.leave() },
		Children:     children,
	}
}

func (c *lightboxChrome) onTap(cx *core.Scope, ev core.PressEvent) {
	if ev.Clicks != 1 || ev.Carried || (ev.Pointer != core.PointerTouch && !touchInput(cx)) {
		return
	}
	if c.zone.GetUntracked() == lightboxHidden {
		c.show(lightboxAll)
	} else {
		c.clear()
	}
}

func (c *lightboxChrome) onPan(ev core.PanEvent) {
	if ev.Phase != core.GestureEnded || ev.Pointer != core.PointerTouch {
		return
	}
	dx, dy := float64(ev.Translation.X), float64(ev.Translation.Y)
	if math.Abs(dx) >= float64(uiPt(defaultSwipeThreshold)) && math.Abs(dx) >= math.Abs(dy)*float64(defaultSwipeMinHorizRatio) {
		c.navigate(dx < 0)
	}
}

// The editor, its selection and the picture share one stage transform.
type lightboxViewport struct {
	cx         *core.Scope
	stage      core.Ref
	fullscreen *core.Signal[bool]
	editor     *core.Signal[imageEditor]
	editing    *core.Memo[bool]
	cursor     *core.Memo[core.Cursor]

	stageSize, displaySize        core.Size
	scale                         *core.Signal[float32]
	pan                           core.Point
	panning                       *core.Signal[bool]
	panStart, pinchStart          core.Point
	pinchScale                    float32
	animScale, animPanX, animPanY *core.AnimatedValue
}

func newLightboxViewport(cx *core.Scope, fullscreen *core.Signal[bool]) *lightboxViewport {
	v := &lightboxViewport{
		cx:         cx,
		fullscreen: fullscreen,
		editor:     core.NewSignalFunc(cx, imageEditor{brush: 1, version: 100}, nil),
		scale:      core.NewSignal[float32](cx, 1),
		panning:    core.NewSignal(cx, false),
		pinchScale: 1,
		animScale:  core.NewAnimatedValue(cx, 1),
		animPanX:   core.NewAnimatedValue(cx, 0),
		animPanY:   core.NewAnimatedValue(cx, 0),
	}
	v.editing = core.NewMemo(cx, func() bool { return v.editor.Get().pixels != nil })
	v.cursor = core.NewMemo(cx, func() core.Cursor {
		return lightboxStageCursor(v.editing.Get(), v.scale.Get(), v.panning.Get())
	})
	return v
}

func (v *lightboxViewport) startEdit(original *image.RGBA) {
	v.resetZoom(false)
	previous := v.editor.GetUntracked()
	e := newImageEditor(original)
	e.color, e.brush, e.version = previous.color, previous.brush, previous.version+1
	v.editor.Set(e)
}

func (v *lightboxViewport) resetEditor() {
	e := v.editor.GetUntracked()
	v.editor.Set(imageEditor{color: e.color, brush: e.brush, version: e.version})
}

func (v *lightboxViewport) canShrink() bool {
	return !v.editing.GetUntracked() && !v.fullscreen.GetUntracked() && v.scale.GetUntracked() <= 1.001 && v.pan == (core.Point{})
}

func (v *lightboxViewport) zoomed() bool {
	return v.scale.Get() > 1.05
}

func (v *lightboxViewport) zoomLabel() string {
	pct := int(math.Round(float64(v.scale.Get()) * 100))
	return fmt.Sprintf("%d%%", max(100, pct))
}

func (v *lightboxViewport) resetZoom(animated bool) {
	v.applyTransform(1, core.Point{}, animated)
}

func (v *lightboxViewport) clampPan(scale float32, pan core.Point) core.Point {
	if scale <= 1 {
		return core.Point{}
	}
	maxX := max(0, (v.displaySize.Width*core.Points(scale)-v.stageSize.Width)/2)
	maxY := max(0, (v.displaySize.Height*core.Points(scale)-v.stageSize.Height)/2)
	return core.Point{X: min(max(pan.X, -maxX), maxX), Y: min(max(pan.Y, -maxY), maxY)}
}

func (v *lightboxViewport) applyTransform(scale float32, pan core.Point, animated bool) {
	v.scale.Set(scale)
	v.pan = pan
	if animated && !v.editing.GetUntracked() && !core.Untracked(v.cx, v.cx.Env().ReduceMotion) {
		cfg := motionZoomSpring()
		v.cx.StartAnimation(core.Parallel(
			core.Spring(v.animScale, float64(scale), cfg),
			core.Spring(v.animPanX, float64(pan.X), cfg),
			core.Spring(v.animPanY, float64(pan.Y), cfg),
		), nil)
	} else {
		v.animScale.Set(float64(scale))
		v.animPanX.Set(float64(pan.X))
		v.animPanY.Set(float64(pan.Y))
	}
}

func (v *lightboxViewport) zoomAround(fromScale float32, from core.Point, scale float32, anchor core.Point, animated bool) {
	scale = min(max(scale, 1), 8)
	if fromScale <= 0 {
		fromScale = 1
	}
	dx := anchor.X - v.stageSize.Width/2
	dy := anchor.Y - v.stageSize.Height/2
	ratio := core.Points(scale / fromScale)
	pan := core.Point{X: dx - (dx-from.X)*ratio, Y: dy - (dy-from.Y)*ratio}
	v.applyTransform(scale, v.clampPan(scale, pan), animated)
}

func (v *lightboxViewport) zoomCentered(scale float32) {
	center := core.Point{X: v.stageSize.Width / 2, Y: v.stageSize.Height / 2}
	v.zoomAround(v.scale.Get(), v.pan, scale, center, true)
}

func (v *lightboxViewport) onPress(ev core.PressEvent, chrome *lightboxChrome) {
	if v.editing.Get() {
		return
	}
	if ev.Clicks != 2 {
		chrome.onTap(v.cx, ev)
		return
	}
	chrome.clear()
	if v.zoomed() {
		v.resetZoom(true)
	} else {
		v.zoomAround(v.scale.Get(), v.pan, 2.5, ev.Position, true)
	}
}

func (v *lightboxViewport) panTo(x, y core.Points) {
	if scale := v.scale.Get(); scale > 1 {
		v.applyTransform(scale, v.clampPan(scale, core.Point{X: x, Y: y}), false)
	}
}

func (v *lightboxViewport) onPan(ev core.PanEvent, stageBox func() core.Size, display *core.Memo[imageDisplay]) {
	if e := v.editor.GetUntracked(); e.pixels != nil {
		point := ev.Position
		if frame, ok := v.stage.Bounds(); ok && frame.Size.Width > 0 && frame.Size.Height > 0 {
			point.X = ev.PagePosition.X - frame.Origin.X
			point.Y = ev.PagePosition.Y - frame.Origin.Y
		}
		size := stageBox()
		x, y := unzoomStagePoint(
			float32(point.X), float32(point.Y), float32(size.Width), float32(size.Height),
			v.scale.Get(), float32(v.pan.X), float32(v.pan.Y),
		)
		e.pan(ev.Phase, core.Point{X: core.Points(x), Y: core.Points(y)}, display.Get())
		v.editor.Set(e)
		return
	}
	switch ev.Phase {
	case core.GestureBegan:
		v.panStart = v.pan
		v.panning.Set(v.scale.Get() > 1)
	case core.GestureChanged, core.GestureEnded:
		v.panTo(v.panStart.X+ev.Translation.X, v.panStart.Y+ev.Translation.Y)
		if ev.Phase == core.GestureEnded {
			v.panning.Set(false)
		}
	case core.GestureCancelled:
		v.panning.Set(false)
	}
}

func (v *lightboxViewport) onPinch(ev core.GestureEvent) {
	switch ev.Phase {
	case core.GestureBegan:
		v.pinchScale, v.pinchStart = v.scale.Get(), v.pan
	case core.GestureChanged, core.GestureEnded:
		if ev.Value > 0 {
			v.zoomAround(v.pinchScale, v.pinchStart, v.pinchScale*ev.Value, ev.Position, false)
		}
	}
}

func (v *lightboxViewport) onWheel(ev core.WheelEvent) bool {
	if ev.Modifiers.Control || !ev.Touchpad {
		factor := float32(math.Exp(float64(ev.Delta.Y) * 0.004))
		scale := v.scale.Get()
		v.zoomAround(scale, v.pan, scale*factor, ev.Position, false)
	} else {
		v.panTo(v.pan.X+ev.Delta.X, v.pan.Y+ev.Delta.Y)
	}
	return true
}

func (v *lightboxViewport) layout(cx *core.Scope, size func() core.Size, source func() core.ImageSource) *core.Memo[imageDisplay] {
	display := core.NewMemo(cx, func() imageDisplay {
		pixels := source().Pixels
		if pixels == nil {
			return imageDisplay{}
		}
		return lightboxDisplay(size(), pixels.Bounds().Size(), v.fullscreen.Get())
	})
	// Re-clamp when a crop or rotation changes the fitted frame, too.
	cx.Effect(func() {
		sz := size()
		if sz.Width <= 0 || sz.Height <= 0 {
			return
		}
		v.stageSize = sz
		v.displaySize = display.Get().frame.Size
		if v.displaySize.Width <= 0 || v.displaySize.Height <= 0 {
			v.displaySize = sz
		}
		if scale := v.scale.GetUntracked(); scale > 1 {
			if pan := v.clampPan(scale, v.pan); pan != v.pan {
				v.applyTransform(scale, pan, false)
			}
		}
	})
	return display
}

func (v *lightboxViewport) view(chrome *lightboxChrome, stageBox func() core.Size, display *core.Memo[imageDisplay], stageOpacity func() (core.Opacity, core.AnimatedNode), children ...core.Node) core.Node {
	return core.View{
		Ref:     &v.stage,
		OnPress: func(ev core.PressEvent) { v.onPress(ev, chrome) },
		OnPan: func(ev core.PanEvent) {
			if ev.Phase == core.GestureBegan {
				chrome.clear()
			}
			if !v.editing.GetUntracked() && v.scale.GetUntracked() == 1 {
				chrome.onPan(ev)
				return
			}
			v.onPan(ev, stageBox, display)
		},
		OnPinch: func(ev core.GestureEvent) {
			if ev.Phase == core.GestureBegan {
				chrome.clear()
			}
			v.onPinch(ev)
		},
		OnWheel: v.onWheel,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pct(100),
				Height:         core.Pct(100),
				Position:       core.Relative,
				Overflow:       core.Hidden,
				Background:     theme.ColorRail,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         v.cursor.Get(),
			}
		},
		Children: []core.Node{core.View{
			StyleFunc: func() core.Style {
				pad := core.All(lightboxPadding(v.fullscreen.Get()))
				if display.Get().frame.Size.Width > 0 {
					pad = core.All(0)
				}
				opacity, fade := stageOpacity()
				return core.Style{
					Opacity:        opacity,
					Width:          core.Pct(100),
					Height:         core.Pct(100),
					Position:       core.Relative,
					Padding:        pad,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Animated: &core.AnimatedStyle{
						Opacity:    fade,
						TranslateX: v.animPanX,
						TranslateY: v.animPanY,
						Scale:      v.animScale,
					},
				}
			},
			Children: append(children, v.cropOverlay(display)),
		}},
	}
}

func (v *lightboxViewport) cropOverlay(display *core.Memo[imageDisplay]) core.Node {
	return core.Show{
		When: func() bool { return !v.editor.Get().crop.Empty() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					style := lightboxFrameStyle(display.Get().cropFrame(v.editor.Get().crop))
					accent := uiRoles(cx).Accent
					style.BorderWidth = uiPt(2)
					style.BorderColor = accent
					style.Background = accent.Faded(0.14)
					return style
				},
			}
		},
	}
}

func (d imageDisplay) pictureStyle() core.Style {
	if d.frame.Size.Width > 0 && d.frame.Size.Height > 0 {
		return lightboxFrameStyle(d.frame)
	}
	return core.Style{Width: core.Pct(100), Height: core.Pct(100)}
}

func lightboxFrameStyle(frame core.Bounds) core.Style {
	return core.Style{
		Position: core.Absolute,
		Left:     core.Pt(frame.Origin.X),
		Top:      core.Pt(frame.Origin.Y),
		Width:    core.Pt(frame.Size.Width),
		Height:   core.Pt(frame.Size.Height),
	}
}

// lightboxStageCursor is the pointer over the image stage: an open hand while
// a zoomed image can be dragged, a closed hand while it is being dragged.
func lightboxStageCursor(editing bool, scale float32, panning bool) core.Cursor {
	switch {
	case editing:
		return core.CursorAuto
	case panning:
		return core.CursorGrabbing
	case scale > 1.0:
		return core.CursorGrab
	default:
		return core.CursorAuto
	}
}

// containBounds fits a w by h picture inside box, centered.
func containBounds(w, h int, box core.Bounds) core.Bounds {
	if w <= 0 || h <= 0 || box.Size.Width <= 0 || box.Size.Height <= 0 {
		return core.Bounds{}
	}
	scale := min(box.Size.Width/core.Points(w), box.Size.Height/core.Points(h))
	size := core.Size{Width: core.Points(w) * scale, Height: core.Points(h) * scale}
	return core.Bounds{
		Origin: core.Point{
			X: box.Origin.X + (box.Size.Width-size.Width)/2,
			Y: box.Origin.Y + (box.Size.Height-size.Height)/2,
		},
		Size: size,
	}
}

func insetBounds(b core.Bounds, d core.Points) core.Bounds {
	b.Origin.X += d
	b.Origin.Y += d
	b.Size.Width -= 2 * d
	b.Size.Height -= 2 * d
	return b
}
