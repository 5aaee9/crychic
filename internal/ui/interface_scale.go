// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"runtime"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

const (
	mobileBaseUIScale     float32     = 1.1
	mobileScaleRampStart  core.Points = 320
	mobileScaleRampEnd    core.Points = 360
	mobileTabletShortEdge core.Points = 600
	mobileScaleStepPct    int         = 2
	// chromeMaxFontScale caps system font scaling on single-line chrome
	// titles, badges, and fixed-height bars so extreme Dynamic Type sizes
	// stay legible without clipping.
	chromeMaxFontScale float32 = 1.35
)

// interfaceScaleBits holds the interface scale factor as float32 bits; zero
// stands for the platform's 100% scale. NSGo scales nothing itself, so every
// size the interface writes down passes through uiPt.
var interfaceScaleBits atomic.Uint32

// baseUIScaleForEnv returns the default 100% interface scale for a device's
// form factor and usable window size. Phones on Android and iOS use 1.1x at
// standard widths (>= 360pt/dp), ramp linearly back to 1.0x across [320, 360]
// in quantized 2% steps so Display Zoom and compact screens do not clip chrome,
// and drop to 1.0x on tablet-sized unfolded foldables (short edge >= 600).
func baseUIScaleForEnv(os core.OS, idiom core.Idiom, window core.Size, barTaken core.Points) float32 {
	if (os != core.OSAndroid && os != core.OSIOS) || idiom != core.IdiomPhone {
		return 1
	}
	if window.Width <= 0 || window.Height <= 0 {
		return mobileBaseUIScale
	}
	usableW := max(window.Width-barTaken, 0)
	shortEdge := min(usableW, window.Height)
	switch {
	case shortEdge >= mobileTabletShortEdge:
		return 1
	case shortEdge >= mobileScaleRampEnd:
		return mobileBaseUIScale
	case shortEdge <= mobileScaleRampStart:
		return 1
	default:
		t := float64(shortEdge-mobileScaleRampStart) / float64(mobileScaleRampEnd-mobileScaleRampStart)
		maxExtra := int(math.Round(float64(mobileBaseUIScale-1) * 100))
		steps := int(math.Round(t * float64(maxExtra) / float64(mobileScaleStepPct)))
		return float32(100+steps*mobileScaleStepPct) / 100
	}
}

func uiScaleForEnv(os core.OS, idiom core.Idiom, window core.Size, barTaken core.Points, pct int) float32 {
	return baseUIScaleForEnv(os, idiom, window, barTaken) * float32(config.NormalizeInterfaceScale(pct)) / 100
}

func uiScaleForOS(goos string, pct int) float32 {
	var os core.OS
	switch goos {
	case "android":
		os = core.OSAndroid
	case "ios":
		os = core.OSIOS
	}
	return uiScaleForEnv(os, core.IdiomPhone, core.Size{}, 0, pct)
}

// uiScale returns the interface scale factor, 1 at 100% on desktop/tablet and
// up to 1.1 at 100% on phones.
func uiScale() float32 {
	if b := interfaceScaleBits.Load(); b != 0 {
		return math.Float32frombits(b)
	}
	return uiScaleForOS(runtime.GOOS, config.DefaultInterfaceScale)
}

// uiPt scales a size the interface writes down by the interface scale.
func uiPt(v core.Points) core.Points { return v * core.Points(uiScale()) }

func scalePt(base core.Points, factor float32) core.Points { return base * core.Points(factor) }

func setEffectiveUIScale(scale float32) {
	if scale <= 0 {
		interfaceScaleBits.Store(0)
		return
	}
	interfaceScaleBits.Store(math.Float32bits(scale))
}

func setUIScale(pct int) {
	setEffectiveUIScale(uiScaleForOS(runtime.GOOS, pct))
}
