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
	lightboxZoomOutDuration = motionPane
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
	fit           core.ResizeMode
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

// openFrom samples the source frame again at dismissal in case it moved.
func (viewer *lightboxSession) openFrom(cx *core.Scope, t *lightboxTarget, origin lightboxOrigin) {
	if t == nil || viewer == nil {
		return
	}
	if viewer.GetUntracked() == nil {
		var next *lightboxOrigin
		if origin.ref != nil && !t.IsVideo && !core.Untracked(cx, cx.Env().ReduceMotion) {
			if _, ok := origin.frame(); ok {
				origin.target = t
				next = &origin
			}
		}
		viewer.origin.Set(next)
	}
	viewer.Set(t)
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
	popupZoom
	viewer    *lightboxSession
	stage     *core.Ref
	pixels    func() (*image.RGBA, uint64)
	pad       func() core.Points
	canShrink func() bool

	layer   core.Ref
	flight  *core.Signal[*lightboxFlight]
	waiting bool
	started *lightboxOrigin
	back    core.BackProgress
}

// newLightboxZoom follows the viewer as it opens: stage is the stage's
// view, pixels the picture it shows, pad the padding around it, and
// canShrink whether the picture still fits the stage as it opened, so it
// can fly back on close.
func (viewer *lightboxSession) newLightboxZoom(cx *core.Scope, stage *core.Ref, pixels func() (*image.RGBA, uint64), pad func() core.Points, canShrink func() bool) *lightboxZoom {
	z := &lightboxZoom{
		popupZoom: popupZoom{progress: core.NewAnimatedValue(cx, 0), closing: core.NewSignal(cx, false)},
		viewer:    viewer,
		stage:     stage,
		pixels:    pixels,
		pad:       pad,
		canShrink: canShrink,
		flight:    core.NewSignal[*lightboxFlight](cx, nil),
	}
	z.onBackProgress = func(event core.BackProgress) { z.previewBack(cx, event) }
	cx.Effect(func() {
		o := viewer.origin.Get()
		t := viewer.Get()
		cx.Untrack(func() {
			if t == nil {
				return
			}
			z.closing.Set(false)
			switch {
			case o == nil || o.target != t:
				// The viewer opened or moved on to a picture without this origin.
				z.progress.Set(1)
				z.land()
				return
			case z.started == o:
				return
			}
			z.started = o
			z.back = core.BackProgress{}
			z.progress.Set(0)
			z.flight.Set(nil)
			z.waiting = true
			// The stage is laid out a frame after the viewer mounts, and the
			// picture may take a few more to decode.
			var try func(left int)
			try = func(left int) {
				cx.RequestAnimationFrame(func(time.Time) {
					z.stage.Measure(func(_, stage core.Bounds, ok bool) {
						if viewer.GetUntracked() != t || viewer.origin.GetUntracked() != o {
							return
						}
						if ok {
							if f, planned := z.plan(o, stage, false); planned {
								z.enter(cx, f)
								return
							}
						}
						if px, _ := z.pixels(); left > 0 && (!ok || px == nil) {
							try(left - 1)
							return
						}
						z.enter(cx, nil)
					})
				})
			}
			try(lightboxZoomWaitFrames)
		})
	})
	cx.Effect(func() {
		if !z.closing.Get() {
			return
		}
		z.animate(cx, true, func() { z.closing.Set(false) })
	})
	return z
}

func (z *lightboxZoom) shell() *popupZoom {
	if z.viewer.origin.Get() == nil {
		return nil
	}
	return &z.popupZoom
}

func (z *lightboxZoom) timing(out bool) (time.Duration, core.Curve) {
	if out && z.back.Phase == core.BackGestureFinish {
		return motionNormal - time.Duration(float64(motionNormal-motionMicro)*float64(z.back.Progress)), core.EaseOut
	}
	if out {
		return lightboxZoomOutDuration, core.EaseOut
	}
	return lightboxZoomInDuration, core.Ease
}

func (z *lightboxZoom) animate(cx *core.Scope, out bool, done func()) {
	end := 1.0
	if out {
		end = 0
	}
	if core.Untracked(cx, cx.Env().ReduceMotion) {
		z.progress.Set(end)
		done()
		return
	}
	duration, curve := z.timing(out)
	cx.StartAnimation(core.Timing(z.progress, end, core.TimingConfig{Duration: duration, Easing: core.BezierEasing(curve)}), func(finished bool) {
		if finished {
			done()
		}
	})
}

func (z *lightboxZoom) enter(cx *core.Scope, f *lightboxFlight) {
	z.flight.Set(f)
	z.waiting = false
	z.animate(cx, false, z.land)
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
	size := px.Bounds().Size()
	if o.fit == core.Contain {
		thumb = containBounds(size.X, size.Y, thumb)
	}
	img := containBounds(size.X, size.Y, insetBounds(stage, z.pad()))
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

// Wait until the preview is within 4% of its destination so the stage
// picture doesn't show through while the thumbnail is still travelling.
const (
	originalRevealStart = 0.96
	previewFadeStart    = 0.98
)

// If the original arrived in flight, reveal it under the preview before
// fading the preview away. Keep the original flight geometry throughout.
func (z *lightboxZoom) replacingPreview(f *lightboxFlight) bool {
	if f.out {
		return false
	}
	pixels, _ := z.pixels()
	return pixels != nil && pixels != f.src.Pixels
}

func (z *lightboxZoom) stageOpacity() (core.Opacity, core.AnimatedNode) {
	f := z.flight.Get()
	if f == nil {
		return core.Alpha(1), nil
	}
	if !z.replacingPreview(f) {
		return core.Alpha(0), nil
	}
	return core.Alpha(1), core.Interpolate(z.progress, core.Interpolation{
		Input: []float64{0, originalRevealStart, previewFadeStart, 1}, Output: []float64{0, 0, 1, 1},
	})
}

// land shows the stage's own picture again.
func (z *lightboxZoom) land() {
	z.flight.Set(nil)
	z.back = core.BackProgress{}
	z.waiting = false
}

// Sample both frames once. Progress, the picture and the dimming layer all
// use the same animated value, including when a release reverses the flight.
func (z *lightboxZoom) prepareReturn(o *lightboxOrigin) {
	if z.flight.GetUntracked() != nil || !z.canShrink() || o.target != z.viewer.GetUntracked() {
		return
	}
	if stage, ok := z.stage.Bounds(); ok {
		if f, ok := z.plan(o, stage, true); ok {
			z.flight.Set(f)
		}
	}
}

func (z *lightboxZoom) previewBack(cx *core.Scope, event core.BackProgress) {
	if z.closing.GetUntracked() || z.waiting {
		return
	}
	if cx.Env().ReduceMotion() {
		if z.back.Phase != 0 {
			z.progress.Set(1)
			z.land()
		}
		return
	}
	switch event.Phase {
	case core.BackGestureStart:
		o := z.viewer.origin.GetUntracked()
		if o == nil {
			return
		}
		if f := z.flight.GetUntracked(); f != nil && !f.out {
			return
		}
		z.prepareReturn(o)
		fallthrough
	case core.BackGestureMove:
		if event.Phase == core.BackGestureStart || z.back.Phase != 0 {
			z.back = event
			z.progress.Set(1 - float64(event.Progress))
		}
	case core.BackGestureCancel:
		if z.back.Phase != 0 {
			z.back = core.BackProgress{}
			cx.StartAnimation(core.Spring(z.progress, 1, motionZoomSpring()), func(finished bool) {
				if finished {
					z.land()
				}
			})
		}
	case core.BackGestureFinish:
		// Finish reports 100%. Keep the last sample for the remaining distance.
		if z.back.Phase != 0 {
			z.back.Phase = event.Phase
		}
	}
}

// The modal owns the exit, even if the thumbnail is no longer available.
func (z *lightboxZoom) shrink(cx *core.Scope) {
	o := z.viewer.origin.GetUntracked()
	if o == nil || z.waiting || z.closing.GetUntracked() || core.Untracked(cx, cx.Env().ReduceMotion) {
		return
	}
	z.prepareReturn(o)
	z.closing.Set(true)
}

// closed forgets the zoom once the viewer has finished closing.
func (z *lightboxZoom) closed() {
	z.started = nil
	z.land()
	z.viewer.origin.Set(nil)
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

	t := z.progress
	lerp := func(from, to float64) core.AnimatedNode {
		return core.Interpolate(t, core.Interpolation{Input: []float64{0, 1}, Output: []float64{from, to}})
	}
	outerX, outerY := lerp(sx, 1), lerp(sy, 1)
	moveX, moveY := lerp(dx, 0), lerp(dy, 0)
	even := lerp(k, 1)
	moving := core.NewSignal(cx, false)
	cx.RequestAnimationFrame(func(time.Time) { moving.Set(true) })
	return core.View{
		TestID: "lightbox-zoom",
		StyleFunc: func() core.Style {
			st := lightboxFrameStyle(img)
			st.Overflow = core.Hidden

			st.Animated = &core.AnimatedStyle{
				TranslateX: moveX,
				TranslateY: moveY,
				ScaleX:     outerX,
				ScaleY:     outerY,
			}
			if z.replacingPreview(f) {
				st.Animated.Opacity = core.Interpolate(t, core.Interpolation{Input: []float64{0, previewFadeStart, 1}, Output: []float64{1, 1, 0}})
			}
			if moving.Get() {
				out := z.closing.Get()
				duration, curve := z.timing(out)
				if out {
					st.CornerRadius = thumbRadius
				}
				st.Transition = core.Transition{Duration: duration, Easing: curve, Properties: core.TransitionBorder}
			} else if !f.out {
				st.CornerRadius = thumbRadius
			}
			return st
		},
		Children: []core.Node{core.Image{
			Source:     f.src,
			ResizeMode: core.Cover,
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
