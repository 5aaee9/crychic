// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"image"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// The image viewer grows a picture out of the thumbnail it was opened from
// and shrinks it back on close, while the viewer's chrome only fades: a
// stand-in picture flies between the two frames in the dialog's layer, over
// the viewer, and hands over to the viewer's own picture once it lands.
const (
	lightboxZoomInDuration  = 280 * time.Millisecond
	lightboxZoomOutDuration = popupZoomDuration
	// lightboxStagePad is the stage's padding around the picture while the
	// viewer is not full screen.
	lightboxStagePad core.Points = 12
	// lightboxZoomWaitFrames is how many frames the zoom waits for the
	// stage and its picture before the viewer opens without it.
	lightboxZoomWaitFrames = 8
)

// lightboxOrigin is the thumbnail a picture opened in the viewer from.
type lightboxOrigin struct {
	ref *core.Ref
	// inset is how far the picture sits inside ref's frame, as a ring
	// around an avatar does, and radius its corner radius there.
	inset, radius core.Points
	// target is what the viewer opened, so a picture the viewer moved on
	// to does not fly back into this thumbnail.
	target *lightboxTarget
}

// frame is where the thumbnail's picture shows in the surface now.
func (o *lightboxOrigin) frame() (core.Bounds, bool) {
	if o == nil || o.ref == nil {
		return core.Bounds{}, false
	}
	b, ok := o.ref.Bounds()
	if !ok {
		return core.Bounds{}, false
	}
	b = insetBounds(b, o.inset)
	if b.Size.Width <= 0 || b.Size.Height <= 0 {
		return core.Bounds{}, false
	}
	return b, true
}

// openLightboxFrom opens t in the image viewer, growing its picture out of
// the thumbnail ref frames, which shows it inset from its edges with corner
// radius radius. Without a thumbnail to grow from, the viewer opens as usual.
func (a *App) openLightboxFrom(cx *core.Scope, t *lightboxTarget, ref *core.Ref, inset, radius core.Points) {
	if t == nil || a.lightbox == nil {
		return
	}
	if a.lightboxOrigin != nil && a.lightbox.GetUntracked() == nil {
		var next *lightboxOrigin
		if ref != nil && !t.IsVideo && !core.Untracked(cx, cx.Env().ReduceMotion) {
			o := &lightboxOrigin{ref: ref, inset: inset, radius: radius, target: t}
			if _, ok := o.frame(); ok {
				next = o
			}
		}
		a.lightboxOrigin.Set(next)
	}
	a.lightbox.Set(t)
}

// lightboxFlight is one trip of the stand-in picture between a thumbnail
// and the viewer's stage, in the dialog layer's points.
type lightboxFlight struct {
	thumb, image core.Bounds
	radius       core.Points
	src          core.ImageSource
	// out flies from the stage back into the thumbnail.
	out bool
}

// lightboxZoom runs the viewer's zoom from and back into its thumbnail.
type lightboxZoom struct {
	a         *App
	stage     *core.Ref
	pixels    func() (*image.RGBA, uint64)
	pad       func() core.Points
	canShrink func() bool

	layer  core.Ref
	flight *core.Signal[*lightboxFlight]
	// hidden hides the stage's picture while the stand-in shows it.
	hidden  *core.Signal[bool]
	started *lightboxOrigin
}

// newLightboxZoom follows the viewer as it opens: stage is the stage's
// view, pixels the picture it shows, pad the padding around it, and
// canShrink whether the picture still fits the stage as it opened, so it
// can fly back on close.
func (a *App) newLightboxZoom(cx *core.Scope, stage *core.Ref, pixels func() (*image.RGBA, uint64), pad func() core.Points, canShrink func() bool) *lightboxZoom {
	z := &lightboxZoom{
		a: a, stage: stage, pixels: pixels, pad: pad, canShrink: canShrink,
		flight: core.NewSignal[*lightboxFlight](cx, nil),
		hidden: core.NewSignal(cx, false),
	}
	if a.lightboxOrigin == nil {
		return z
	}
	cx.Effect(func() {
		o := a.lightboxOrigin.Get()
		t := a.lightbox.Get()
		cx.Untrack(func() {
			switch {
			case t == nil:
				return
			case o == nil || o.target != t:
				// The viewer opened or moved on to a picture without this origin.
				z.land()
				return
			case z.started == o:
				return
			}
			z.started = o
			z.flight.Set(nil)
			z.hidden.Set(true)
			// The stage is laid out a frame after the viewer mounts, and the
			// picture may take a few more to decode.
			var try func(left int)
			try = func(left int) {
				cx.RequestAnimationFrame(func(time.Time) {
					z.stage.Measure(func(_, stage core.Bounds, ok bool) {
						if a.lightbox.GetUntracked() != t || a.lightboxOrigin.GetUntracked() != o {
							z.land()
							return
						}
						if ok {
							if f, planned := z.plan(o, stage, false); planned {
								z.flight.Set(f)
								return
							}
						}
						if px, _ := z.pixels(); left > 0 && (!ok || px == nil) {
							try(left - 1)
							return
						}
						z.land()
					})
				})
			}
			try(lightboxZoomWaitFrames)
		})
	})
	return z
}

// plan works out a flight between o's thumbnail and the stage's picture,
// with the stage framed by stage in the surface.
func (z *lightboxZoom) plan(o *lightboxOrigin, stage core.Bounds, out bool) (*lightboxFlight, bool) {
	thumb, ok := o.frame()
	if !ok {
		return nil, false
	}
	layer, ok := z.layer.Bounds()
	if !ok || !overlaps(thumb, layer) {
		return nil, false
	}
	px, ver := z.pixels()
	if px == nil || px.Bounds().Dx() <= 0 || px.Bounds().Dy() <= 0 {
		return nil, false
	}
	img := containBounds(px.Bounds().Dx(), px.Bounds().Dy(), insetBounds(stage, z.pad()))
	if img.Size.Width <= 0 || img.Size.Height <= 0 {
		return nil, false
	}
	return &lightboxFlight{
		thumb:  offsetBounds(thumb, layer.Origin),
		image:  offsetBounds(img, layer.Origin),
		radius: o.radius,
		src:    core.ImageSource{Pixels: px, Version: ver},
		out:    out,
	}, true
}

// land shows the stage's own picture again.
func (z *lightboxZoom) land() {
	z.flight.Set(nil)
	z.hidden.Set(false)
}

// shrink flies the picture back into its thumbnail as the viewer closes,
// reporting whether it does.
func (z *lightboxZoom) shrink(cx *core.Scope) bool {
	a := z.a
	if a.lightboxOrigin == nil || core.Untracked(cx, cx.Env().ReduceMotion) || !z.canShrink() {
		return false
	}
	if f := z.flight.GetUntracked(); f != nil {
		// Closed mid flight: the stage's own picture fades with the viewer.
		if !f.out {
			z.land()
		}
		return false
	}
	o := a.lightboxOrigin.GetUntracked()
	if o == nil || o.target != a.lightbox.GetUntracked() {
		return false
	}
	stage, ok := z.stage.Bounds()
	if !ok {
		return false
	}
	f, ok := z.plan(o, stage, true)
	if !ok {
		return false
	}
	z.hidden.Set(true)
	z.flight.Set(f)
	return true
}

// closed forgets the zoom once the viewer has finished closing.
func (z *lightboxZoom) closed() {
	z.started = nil
	z.land()
	if z.a.lightboxOrigin != nil {
		z.a.lightboxOrigin.Set(nil)
	}
}

// Layer is the stand-in picture, which lies over the dialog.
func (z *lightboxZoom) Layer() core.Node {
	return core.View{
		Ref:           &z.layer,
		PointerEvents: core.PointerEventsNone,
		Style: core.Style{
			Position: core.Absolute,
			Left:     core.Pt(0),
			Top:      core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
		},
		Children: []core.Node{core.Dynamic(func(cx *core.Scope) core.Node {
			f := z.flight.Get()
			if f == nil {
				return nil
			}
			return z.flightView(cx, f)
		})},
	}
}

// flightView is the stand-in picture of one flight. It is laid out on the
// stage's picture; transforms move and size it onto the thumbnail at
// progress 0. The outer view scales on each axis to clip the picture to
// the frame between the two, and the picture inside undoes that to scale
// evenly, so it covers the thumbnail as the thumbnail covers it.
func (z *lightboxZoom) flightView(cx *core.Scope, f *lightboxFlight) core.Node {
	img, thumb := f.image, f.thumb
	sx := float64(thumb.Size.Width / img.Size.Width)
	sy := float64(thumb.Size.Height / img.Size.Height)
	k := math.Max(sx, sy)
	dx := float64((thumb.Origin.X + thumb.Size.Width/2) - (img.Origin.X + img.Size.Width/2))
	dy := float64((thumb.Origin.Y + thumb.Size.Height/2) - (img.Origin.Y + img.Size.Height/2))
	// The corner radius is drawn before the outer view scales, so the
	// thumbnail's radius is divided by the smaller scale to round it fully.
	thumbRadius := f.radius / core.Points(math.Max(math.Min(sx, sy), 1e-3))

	start, end := 0.0, 1.0
	radiusFrom, radiusTo := thumbRadius, core.Points(0)
	duration := lightboxZoomInDuration
	if f.out {
		start, end = 1, 0
		radiusFrom, radiusTo = 0, thumbRadius
		duration = lightboxZoomOutDuration
	}
	t := core.NewAnimatedValue(cx, start)
	lerp := func(from, to float64) core.AnimatedNode {
		return core.Interpolate(t, core.Interpolation{Input: []float64{0, 1}, Output: []float64{from, to}})
	}
	outerX, outerY := lerp(sx, 1), lerp(sy, 1)
	moveX, moveY := lerp(dx, 0), lerp(dy, 0)
	even := lerp(k, 1)
	radius := core.NewSignal(cx, radiusFrom)
	moving := core.NewSignal(cx, false)

	cx.RequestAnimationFrame(func(time.Time) {
		moving.Set(true)
		radius.Set(radiusTo)
		cx.StartAnimation(core.Timing(t, end, core.TimingConfig{
			Duration: duration,
			Easing:   core.BezierEasing(snappyCurve),
		}), func(bool) {
			if !f.out && z.flight.GetUntracked() == f {
				z.land()
			}
		})
	})

	return core.View{
		TestID: "lightbox-zoom",
		StyleFunc: func() core.Style {
			st := core.Style{
				Position:     core.Absolute,
				Left:         core.Pt(img.Origin.X),
				Top:          core.Pt(img.Origin.Y),
				Width:        core.Pt(img.Size.Width),
				Height:       core.Pt(img.Size.Height),
				Overflow:     core.Hidden,
				CornerRadius: radius.Get(),
				Animated: &core.AnimatedStyle{
					TranslateX: moveX,
					TranslateY: moveY,
					ScaleX:     outerX,
					ScaleY:     outerY,
				},
			}
			if moving.Get() {
				st.Transition = core.Transition{Duration: duration, Easing: snappyCurve, Properties: core.TransitionBorder}
			}
			return st
		},
		Children: []core.Node{core.Image{
			Source:       f.src,
			ResizeMode:   core.Cover,
			FadeDuration: imageFadeDuration(),
			Style: core.Style{
				Width:  core.Pct(100),
				Height: core.Pct(100),
				Animated: &core.AnimatedStyle{
					ScaleX: core.Div(even, outerX),
					ScaleY: core.Div(even, outerY),
				},
			},
		}},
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

// offsetBounds moves b into the coordinates of a view at origin.
func offsetBounds(b core.Bounds, origin core.Point) core.Bounds {
	b.Origin.X -= origin.X
	b.Origin.Y -= origin.Y
	return b
}

func overlaps(a, b core.Bounds) bool {
	return a.Origin.X < b.Origin.X+b.Size.Width && b.Origin.X < a.Origin.X+a.Size.Width &&
		a.Origin.Y < b.Origin.Y+b.Size.Height && b.Origin.Y < a.Origin.Y+a.Size.Height
}
