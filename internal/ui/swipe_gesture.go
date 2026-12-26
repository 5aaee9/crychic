// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
)

const (
	defaultSwipeMinHorizRatio = float32(2.5) // ~21.8° cone from horizontal
	defaultSwipeThreshold     = core.Points(44)
	defaultSwipeMaxPull       = core.Points(56)
	defaultSwipePanActiveX    = core.Points(10)
	defaultSwipePanFailY      = core.Points(12)
)

// horizontalSwipeDirection identifies which way a horizontal swipe row is pulled.
type horizontalSwipeDirection uint8

const (
	swipeDirNone  horizontalSwipeDirection = iota
	swipeDirLeft                           // right-to-left (negative TranslateX)
	swipeDirRight                          // left-to-right (positive TranslateX)
)

type swipeSource uint8

const (
	swipeNone swipeSource = iota
	swipeTouchpad
	swipeTouchscreen
)

// horizontalSwipeConfig configures a reusable horizontal swipe-to-action gesture
// shared across touchpad two-finger swipes and touchscreen finger drags.
type horizontalSwipeConfig struct {
	// CanSwipeLeft and CanSwipeRight report whether swiping in that direction
	// is currently enabled. Leaving either nil disables that direction.
	CanSwipeLeft  func() bool
	CanSwipeRight func() bool

	// OnCommitLeft and OnCommitRight run when a swipe in that direction is
	// released past Threshold.
	OnCommitLeft  func()
	OnCommitRight func()

	// OnBegin runs when a swipe gesture starts (for example, to record user input).
	OnBegin func()

	// Threshold is the visual pull distance required to arm a commit (default 44pt).
	Threshold core.Points
	// MaxPull is the distance before rubber-banding begins (default 56pt).
	MaxPull core.Points
	// MinHorizRatio is the touchpad WheelActivation horizontal-to-vertical ratio (default 2.5).
	MinHorizRatio float32
	// PanActiveX and PanFailY configure touchscreen PanActivation (defaults 10pt, 12pt).
	PanActiveX core.Points
	PanFailY   core.Points
}

// horizontalSwipe manages the gesture state, animated offset, progress, and
// armed signals for a horizontal swipe-to-action row.
type horizontalSwipe struct {
	TranslateX *core.AnimatedValue
	Progress   *core.Signal[float32]
	Armed      *core.Signal[bool]
	Direction  *core.Signal[horizontalSwipeDirection]

	cx           *core.Scope
	cfg          horizontalSwipeConfig
	active       swipeSource
	rawX         float64
	touchOriginX float64
}

func newHorizontalSwipe(cx *core.Scope, cfg horizontalSwipeConfig) *horizontalSwipe {
	if cfg.Threshold <= 0 {
		cfg.Threshold = defaultSwipeThreshold
	}
	if cfg.MaxPull <= 0 {
		cfg.MaxPull = defaultSwipeMaxPull
	}
	if cfg.MinHorizRatio <= 0 {
		cfg.MinHorizRatio = defaultSwipeMinHorizRatio
	}
	if cfg.PanActiveX <= 0 {
		cfg.PanActiveX = defaultSwipePanActiveX
	}
	if cfg.PanFailY <= 0 {
		cfg.PanFailY = defaultSwipePanFailY
	}
	return &horizontalSwipe{
		TranslateX: core.NewAnimatedValue(cx, 0),
		Progress:   core.NewSignal[float32](cx, 0),
		Armed:      core.NewSignal(cx, false),
		Direction:  core.NewSignal(cx, swipeDirNone),
		cx:         cx,
		cfg:        cfg,
	}
}

func (s *horizontalSwipe) canLeft() bool {
	return s.cfg.CanSwipeLeft != nil && s.cfg.CanSwipeLeft()
}

func (s *horizontalSwipe) canRight() bool {
	return s.cfg.CanSwipeRight != nil && s.cfg.CanSwipeRight()
}

func (s *horizontalSwipe) applyRaw(rawX float64, canLeft, canRight bool) {
	if !canLeft && rawX < 0 {
		rawX = 0
	}
	if !canRight && rawX > 0 {
		rawX = 0
	}
	s.rawX = rawX

	maxPull := float64(uiPt(s.cfg.MaxPull))
	threshold := float64(uiPt(s.cfg.Threshold))
	var lo, hi float64
	if canLeft {
		lo = -maxPull
	}
	if canRight {
		hi = maxPull
	}
	visualX := core.RubberBandClamp(s.rawX, lo, hi, maxPull*1.5)
	s.TranslateX.Set(visualX)

	wasArmed := s.Armed.GetUntracked()
	var armed bool
	switch {
	case visualX < 0:
		s.Direction.Set(swipeDirLeft)
		s.Progress.Set(clamp01(float32(-visualX / threshold)))
		armed = -visualX >= threshold
	case visualX > 0:
		s.Direction.Set(swipeDirRight)
		s.Progress.Set(clamp01(float32(visualX / threshold)))
		armed = visualX >= threshold
	default:
		s.Direction.Set(swipeDirNone)
		s.Progress.Set(0)
	}
	s.Armed.Set(armed)
	if armed && !wasArmed {
		mobile.PlayHaptic(s.cx, mobile.HapticMedium)
	}
}

// Reset cancels any active swipe and returns the row to rest.
func (s *horizontalSwipe) Reset(animate bool) {
	s.active = swipeNone
	s.rawX = 0
	s.touchOriginX = 0
	if animate && !core.Untracked(s.cx, s.cx.Env().ReduceMotion) {
		s.cx.StartAnimation(core.Spring(s.TranslateX, 0, core.SpringConfig{Stiffness: 340, Damping: 32, Mass: 1}), nil)
	} else {
		s.TranslateX.Set(0)
	}
	s.Direction.Set(swipeDirNone)
	s.Progress.Set(0)
	s.Armed.Set(false)
}

func (s *horizontalSwipe) commit(dir horizontalSwipeDirection, canLeft, canRight bool) {
	switch dir {
	case swipeDirLeft:
		if canLeft && s.cfg.OnCommitLeft != nil {
			s.cfg.OnCommitLeft()
		}
	case swipeDirRight:
		if canRight && s.cfg.OnCommitRight != nil {
			s.cfg.OnCommitRight()
		}
	}
}

// OnWheel handles touchpad two-finger horizontal swipe gestures.
func (s *horizontalSwipe) OnWheel(ev core.WheelEvent) bool {
	if !ev.Touchpad || s.active == swipeTouchscreen {
		return false
	}
	canL, canR := s.canLeft(), s.canRight()
	switch ev.Phase {
	case core.GestureBegan:
		if !canL && !canR {
			return false
		}
		if s.cfg.OnBegin != nil {
			s.cfg.OnBegin()
		}
		s.TranslateX.Stop()
		s.active = swipeTouchpad
		s.rawX = 0
		if ev.Delta.X != 0 {
			s.applyRaw(float64(ev.Delta.X), canL, canR)
		}
	case core.GestureChanged:
		if s.active != swipeTouchpad {
			return false
		}
		if !canL && !canR {
			s.Reset(true)
			return true
		}
		s.applyRaw(s.rawX+float64(ev.Delta.X), canL, canR)
	case core.GestureEnded, core.GestureCancelled:
		if s.active != swipeTouchpad {
			return false
		}
		dir := s.Direction.GetUntracked()
		committed := ev.Phase == core.GestureEnded && s.Armed.GetUntracked()
		s.Reset(true)
		if committed {
			s.commit(dir, canL, canR)
		}
	}
	return true
}

// OnPan handles touchscreen horizontal swipe gestures.
func (s *horizontalSwipe) OnPan(ev core.PanEvent) {
	if ev.Pointer != core.PointerTouch || s.active == swipeTouchpad {
		return
	}
	canL, canR := s.canLeft(), s.canRight()
	switch ev.Phase {
	case core.GestureBegan:
		if !canL && !canR {
			return
		}
		if s.cfg.OnBegin != nil {
			s.cfg.OnBegin()
		}
		s.TranslateX.Stop()
		s.active = swipeTouchscreen
		slop := float64(uiPt(s.cfg.PanActiveX))
		tx := float64(ev.Translation.X)
		switch {
		case tx < 0 && canL:
			s.touchOriginX = max(tx, -slop)
		case tx > 0 && canR:
			s.touchOriginX = min(tx, slop)
		default:
			s.touchOriginX = 0
		}
		s.applyRaw(tx-s.touchOriginX, canL, canR)
	case core.GestureChanged:
		if s.active != swipeTouchscreen {
			return
		}
		if !canL && !canR {
			s.Reset(true)
			return
		}
		s.applyRaw(float64(ev.Translation.X)-s.touchOriginX, canL, canR)
	case core.GestureEnded, core.GestureCancelled:
		if s.active != swipeTouchscreen {
			return
		}
		if ev.Phase == core.GestureEnded && (canL || canR) {
			s.applyRaw(float64(ev.Translation.X)-s.touchOriginX, canL, canR)
		}
		dir := s.Direction.GetUntracked()
		committed := ev.Phase == core.GestureEnded && s.Armed.GetUntracked()
		s.Reset(true)
		if committed {
			s.commit(dir, canL, canR)
		}
	}
}

// WheelActivation returns the touchpad wheel activation filter for this swipe.
func (s *horizontalSwipe) WheelActivation() core.WheelActivation {
	return core.WheelActivation{
		Source:             core.WheelTouchpad,
		MinHorizontalRatio: s.cfg.MinHorizRatio,
	}
}

// PanActivation returns the touchscreen pan activation thresholds for this swipe.
func (s *horizontalSwipe) PanActivation() core.PanActivation {
	return core.PanActivation{
		ActiveOffsetX: uiPt(s.cfg.PanActiveX),
		FailOffsetY:   uiPt(s.cfg.PanFailY),
	}
}

// Apply attaches the touchpad and touchscreen swipe handlers and activation
// filters to v.
func (s *horizontalSwipe) Apply(v *core.View) {
	v.OnWheel = s.OnWheel
	v.WheelActivation = s.WheelActivation()
	v.OnPan = s.OnPan
	v.PanActivation = s.PanActivation()
}
