// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package theme turns a color scheme, an accent and the user's contrast
// into the colors Crychic draws with.
package theme

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
)

// MinTextContrast is WCAG's floor for normal-size text.
const MinTextContrast = 4.5

func linear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

// Luminance is c's relative luminance as WCAG defines it.
func Luminance(c core.Color) float64 {
	r, g, b, _ := c.Components()
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

// Contrast is the WCAG contrast ratio of a and b, from 1 to 21.
func Contrast(a, b core.Color) float64 {
	la, lb := Luminance(a), Luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// oklab returns c's OKLab a and b.
func oklab(c core.Color) (a, b float64) {
	r, g, bl, _ := c.Components()
	lr, lg, lb := linear(r), linear(g), linear(bl)
	l := math.Cbrt(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)
	m := math.Cbrt(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)
	s := math.Cbrt(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)
	return 1.9779984951*l - 2.4285922050*m + 0.4505937099*s, 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
}

// Hue is c's OKLCH hue in degrees.
func Hue(c core.Color) float64 {
	a, b := oklab(c)
	deg := math.Mod(math.Atan2(b, a)*180/math.Pi, 360)
	if deg < 0 {
		deg += 360
	}
	return deg
}

// Chroma is c's OKLCH chroma.
func Chroma(c core.Color) float64 {
	a, b := oklab(c)
	return math.Hypot(a, b)
}

// OnColor picks the text color for a fill of bg: the scheme's own dark
// or light text, whichever contrasts more, falling back to near black or
// white when neither reaches MinTextContrast.
func OnColor(bg, dark, light core.Color) core.Color {
	if !dark.Dark() {
		dark = light
	}
	if !dark.Dark() {
		dark = core.RGB(0x11111b)
	}
	if light.Dark() {
		light = core.RGB(0xffffff)
	}
	best := light
	if Contrast(bg, dark) > Contrast(bg, light) {
		best = dark
	}
	if Contrast(bg, best) >= MinTextContrast {
		return best
	}
	black, white := core.RGB(0x11111b), core.RGB(0xffffff)
	if Contrast(bg, black) > Contrast(bg, white) {
		if Contrast(bg, black) > Contrast(bg, best) {
			return black
		}
	} else if Contrast(bg, white) > Contrast(bg, best) {
		return white
	}
	return best
}

// Readable returns fg, or fg moved toward white or black, whichever
// contrasts more with bg, just far enough to contrast least with it.
func Readable(fg, bg core.Color, least float64) core.Color {
	fg = fg.Over(bg)
	if Contrast(fg, bg) >= least {
		return fg
	}
	toward := core.RGB(0xffffff)
	if Contrast(core.RGB(0x000000), bg) > Contrast(toward, bg) {
		toward = core.RGB(0x000000)
	}
	// The least mix that reaches the contrast, found by halving: 8 steps
	// land within half a percent of it.
	lo, hi := float32(0), float32(1)
	for range 8 {
		mid := (lo + hi) / 2
		if Contrast(nsui.Mix(fg, toward, mid), bg) >= least {
			hi = mid
		} else {
			lo = mid
		}
	}
	return nsui.Mix(fg, toward, hi)
}
