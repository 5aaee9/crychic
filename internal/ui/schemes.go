// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/theme"
)

// AccentInfo describes an accent override option.
type AccentInfo struct {
	ID  config.AccentChoice
	hue float64
}

// AvailableAccents lists the accent override options (AccentDefault first).
var AvailableAccents = []AccentInfo{
	{ID: config.AccentDefault},
	{ID: config.AccentBlue, hue: 260},
	{ID: config.AccentLavender, hue: 278},
	{ID: config.AccentMauve, hue: 305},
	{ID: config.AccentPink, hue: 340},
	{ID: config.AccentRed, hue: 18},
	{ID: config.AccentPeach, hue: 50},
	{ID: config.AccentYellow, hue: 86},
	{ID: config.AccentGreen, hue: 145},
	{ID: config.AccentTeal, hue: 192},
}

type paletteKey struct {
	variant  string
	contrast config.Contrast
	accent   config.AccentChoice
}

var (
	paletteCacheMu sync.RWMutex
	paletteCache   = make(map[paletteKey]Palette)
	mochaRamp      = theme.Lookup("catppuccin-mocha", true).Ramp
)

// PaletteFor returns the resolved, cached Palette of variant v at contrast c
// with an optional accent override.
func PaletteFor(v theme.Variant, c config.Contrast, accent config.AccentChoice) Palette {
	key := paletteKey{variant: v.ID, contrast: c, accent: accent}

	paletteCacheMu.RLock()
	if p, ok := paletteCache[key]; ok {
		paletteCacheMu.RUnlock()
		return p
	}
	paletteCacheMu.RUnlock()

	to := v.RampFor(c)
	cs, err := core.NewAnchorScheme(mochaRamp[:], to[:])
	if err != nil {
		panic(err)
	}
	p := MapPalette(MochaPalette(), cs)
	p.AccentFG = theme.OnColor(p.Blue, p.Crust, p.Text)
	p = ApplyAccent(p, accent)

	paletteCacheMu.Lock()
	paletteCache[key] = p
	paletteCacheMu.Unlock()
	return p
}

// ApplyAccent rotates p's primary accent roles to the requested accent hue
// while preserving the scheme's lightness and chroma characteristics.
func ApplyAccent(p Palette, accent config.AccentChoice) Palette {
	if accent == config.AccentDefault {
		return p
	}
	var targetHue float64
	found := false
	for _, a := range AvailableAccents {
		if a.ID == accent {
			targetHue = a.hue
			found = true
			break
		}
	}
	if !found {
		return p
	}
	delta := float32(targetHue - theme.Hue(p.Blue))
	rot := core.OKLCHScheme{Hue: delta}
	p.Blue = rot.Map(p.Blue)
	p.FocusRing = rot.Map(p.FocusRing)
	p.SelectionBG = rot.Map(p.SelectionBG)
	p.AccentFG = theme.OnColor(p.Blue, p.Crust, p.Text)
	return p
}

// toggleSelectedBG returns the raised fill of a toggle group's selected
// segment, which sits on the translucent ActiveBG track over a card. Light
// schemes get a near-white lift above the card; dark schemes stack a stronger
// Text tint over the track, eased off until Text keeps 4.5:1 on it.
func toggleSelectedBG(p Palette) core.Color {
	_, _, _, trackAlpha := p.ActiveBG.Components()
	track := nsui.Mix(p.CardBG, p.Text, float32(trackAlpha))
	if !p.ViewBG.Dark() {
		return nsui.Mix(p.CardBG, core.RGB(0xffffff), 0.75)
	}
	for a := 0.2; a > 0.08; a -= 0.01 {
		if c := nsui.Mix(track, p.Text, float32(a)); theme.Contrast(c, p.Text) >= theme.MinTextContrast {
			return c
		}
	}
	return nsui.Mix(track, p.Text, 0.08)
}
