// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/theme"
)

func accentLabel(cx *core.Scope, id config.AccentChoice) string {
	switch id {
	case config.AccentBlue:
		return locales.AccentBlue(cx)
	case config.AccentLavender:
		return locales.AccentLavender(cx)
	case config.AccentMauve:
		return locales.AccentMauve(cx)
	case config.AccentPink:
		return locales.AccentPink(cx)
	case config.AccentRed:
		return locales.AccentRed(cx)
	case config.AccentPeach:
		return locales.AccentPeach(cx)
	case config.AccentYellow:
		return locales.AccentYellow(cx)
	case config.AccentGreen:
		return locales.AccentGreen(cx)
	case config.AccentTeal:
		return locales.AccentTeal(cx)
	case config.AccentSystem:
		return locales.AccentSystem(cx)
	default:
		return locales.AppearanceAccentDefault(cx)
	}
}

// sameHue is how close in OKLCH hue a preset may come to the scheme's own
// accent before the two swatches read as one.
const sameHue = 12

// accentSection lists the accent choices as swatches in the shown scheme:
// its own accent, the system's where it reports one, the presets that
// differ from the scheme's own, and a color of the user's own.
func (s *settingsState) accentSection(cx *core.Scope) core.Node {
	a := s.app
	accentOf := func(choice config.AccentChoice) core.Color {
		l := a.look()
		l.Accent = choice
		if choice == config.AccentSystem {
			l.SystemAccent = cx.Env().AccentColor()
		}
		return RolesFor(a.variant(a.isDark()), l).Accent
	}
	swatches := []core.Node{
		s.accentSwatch(cx, config.AccentDefault, accentOf),
		core.Show{
			When: func() bool { return cx.Env().AccentColor() != 0 },
			Then: func(cx *core.Scope) core.Node { return s.accentSwatch(cx, config.AccentSystem, accentOf) },
		},
	}
	for _, ac := range theme.Accents[1:] {
		distinct := func() bool {
			d := math.Abs(theme.Hue(accentOf(ac.ID)) - theme.Hue(accentOf(config.AccentDefault)))
			return math.Min(d, 360-d) >= sameHue
		}
		swatches = append(swatches, core.Show{
			When: func() bool { return distinct() || a.accentColor.Get() == ac.ID },
			Then: func(cx *core.Scope) core.Node { return s.accentSwatch(cx, ac.ID, accentOf) },
		})
	}
	swatches = append(swatches, s.customAccentSwatch(cx, accentOf))
	shown := func() string {
		accent := a.accentColor.Get()
		if _, ok := accent.Custom(); ok {
			return string(accent)
		}
		return accentLabel(cx, accent)
	}
	return a.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceAccent(cx) }, nil,
		a.lockable(cx, "appearance.accent", nil, shown, core.View{
			Style: core.Style{
				Direction:  core.Row,
				Wrap:       core.Wrap,
				AlignItems: core.AlignCenter,
				Padding:    edgesXY(uiPt(14), uiPt(12)),
				Gap:        uiPt(10),
			},
			Children: swatches,
		}),
	)
}

func (s *settingsState) accentSwatch(cx *core.Scope, choice config.AccentChoice, accentOf func(config.AccentChoice) core.Color) core.Node {
	a := s.app
	label := func() string { return accentLabel(cx, choice) }
	chosen := func() bool { return a.accentColor.Get() == choice }
	return core.View{
		TestID:    "accent-" + string(choice),
		Role:      core.RoleRadio,
		Checked:   chosen,
		LabelFunc: label,
		Tooltip:   a.tooltipFunc(label),
		OnPress:   func(core.PressEvent) { a.setAccentColor(choice) },
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pt(uiPt(26)),
				Height:         core.Pt(uiPt(26)),
				CornerRadius:   uiPt(999),
				Background:     accentOf(choice),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Opacity: core.Alpha(0.85)},
				BorderWidth:    1,
				BorderColor:    a.roles().Hairline,
			}
		},
		Children: []core.Node{
			core.Show{
				When: chosen,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{FontSize: uiPt(13), Color: theme.OnColor(accentOf(choice), p.Rail, p.Text)}
						},
					}
				},
			},
		},
	}
}

// customAccentSwatch opens a color picker for an accent of the user's own:
// a neutral circle until one is chosen, then that accent as it shows.
func (s *settingsState) customAccentSwatch(cx *core.Scope, accentOf func(config.AccentChoice) core.Color) core.Node {
	a := s.app
	open := core.NewSignal(cx, false)
	label := func() string { return locales.AccentCustom(cx) }
	custom := func() bool { _, ok := a.accentColor.Get().Custom(); return ok }
	picked := func() core.Color {
		if rgb, ok := a.accentColor.Get().Custom(); ok {
			return core.RGB(rgb)
		}
		return accentOf(config.AccentDefault)
	}
	choice := func(c core.Color) config.AccentChoice { return config.CustomAccent(uint32(c) >> 8) }
	return base.Popover{
		Open:          open.Get,
		OnOpenChange:  func(v bool, _ base.Reason) { open.Set(v) },
		Placement:     core.PlaceBottom,
		Align:         core.AlignCenter,
		Offset:        uiPt(6),
		Margin:        uiPt(8),
		LabelFunc:     label,
		TestID:        "accent-custom",
		Tooltip:       a.tooltipFunc(label),
		StartingStyle: popoverEnterStyle(motionFromAbove),
		EndingStyle:   popoverExitStyle(),
		PopupStyleFunc: func() core.Style {
			st := a.adwMenuPopupStyle()
			st.Padding = core.All(uiPt(12))
			return st
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Width:          core.Pt(uiPt(26)),
				Height:         core.Pt(uiPt(26)),
				CornerRadius:   uiPt(999),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Background:     p.Fill,
				Hover:          &core.Style{Background: p.FillStrong},
			}
			if custom() {
				st.Background, st.BorderWidth, st.BorderColor = p.Accent, 1, p.Hairline
				st.Hover = &core.Style{Opacity: core.Alpha(0.85)}
			}
			return st
		},
		Trigger: core.Show{
			When: custom,
			Then: func(cx *core.Scope) core.Node {
				return core.Icon{SVG: lucide.Check(), StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{FontSize: uiPt(13), Color: theme.OnColor(p.Accent, p.Rail, p.Text)}
				}}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.Icon{SVG: lucide.Plus(), Style: core.Style{FontSize: uiPt(14), Color: theme.ColorTextSecondary}}
			},
		},
		Children: []core.Node{
			nsui.ColorPicker{
				TestID:      "accent-custom-picker",
				NoAlpha:     true,
				Value:       picked,
				OnChange:    func(c core.Color, _ string) { a.previewAccentColor(choice(c)) },
				OnChangeEnd: func(c core.Color, _ string) { a.setAccentColor(choice(c)) },
			},
		},
	}
}
