// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"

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
	default:
		return locales.AppearanceAccentDefault(cx)
	}
}

func (s *settingsState) interfacePage(cx *core.Scope) core.Node {
	dark := s.app.isDark
	contrast := func() config.Contrast { return s.app.contrast.Get() }
	accent := func() config.AccentChoice { return s.app.accentColor.Get() }
	schemeDot := func(v func() theme.Variant, pick func(Palette) core.Color) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Width:        core.Pt(10),
					Height:       core.Pt(10),
					CornerRadius: 999,
					Background:   pick(PaletteFor(v(), contrast(), accent())),
				}
			},
		}
	}

	families := theme.Families()
	schemeRows := make([]core.Node, 0, len(families))
	// variantRows holds the rows that pick a variant within the selected
	// family: its dark flavors while dark, its contrast levels if it has them.
	var variantRows []core.Node
	var anyVariant []func() bool
	for _, family := range families {
		// rowVariant is the variant the row stands for in an appearance: the
		// chosen one when it is in this family, else the family's default.
		rowVariant := func(d bool) theme.Variant {
			if v := s.app.variant(d); v.Family == family {
				return v
			}
			return theme.Members(family, d)[0]
		}
		selected := func() bool { return s.app.variant(dark()).Family == family }
		preview := core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Padding:      edgesXY(7, 5),
					CornerRadius: 999,
					Background:   s.app.palette().Hover,
				}
			},
			Children: []core.Node{
				schemeDot(func() theme.Variant { return rowVariant(dark()) }, func(p Palette) core.Color { return p.View }),
				schemeDot(func() theme.Variant { return rowVariant(dark()) }, func(p Palette) core.Color { return p.Card }),
				schemeDot(func() theme.Variant { return rowVariant(dark()) }, func(p Palette) core.Color { return p.Accent }),
			},
		}
		checkSlot := core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.Show{
					When: selected,
					Then: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Check(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: s.app.palette().Accent}
							},
						}
					},
				},
			},
		}
		title := func() string {
			if dark() && len(theme.Members(family, true)) > 1 {
				return family
			}
			return rowVariant(dark()).Name
		}
		schemeRows = append(schemeRows, s.app.adwActionRowWithPrefixFunc(
			cx,
			preview,
			title,
			nil,
			checkSlot,
			func() { s.app.setSchemes(rowVariant(false).ID, rowVariant(true).ID) },
		))

		if flavors := theme.Members(family, true); len(flavors) > 1 {
			opts := make([]adwToggleOption, 0, len(flavors))
			for _, v := range flavors {
				opts = append(opts, adwToggleOption{
					LabelFunc: func() string { return v.Flavor },
					Active:    func() bool { return s.app.variant(true).ID == v.ID },
					OnPress:   func() { s.app.setSchemes(rowVariant(false).ID, v.ID) },
				})
			}
			visible := func() bool { return selected() && dark() }
			anyVariant = append(anyVariant, visible)
			variantRows = append(variantRows, core.Show{
				When: visible,
				Then: func(cx *core.Scope) core.Node {
					return s.app.adwInlineToggleRow(cx, func() string { return locales.AppearanceVariant(cx) }, opts)
				},
			})
		}
		if rowVariant(true).HasContrastLevels() {
			level := func(c config.Contrast, label func(*core.Scope) string) adwToggleOption {
				return adwToggleOption{
					LabelFunc: func() string { return label(cx) },
					Active:    func() bool { return contrast() == c },
					OnPress:   func() { s.app.setContrast(c) },
				}
			}
			opts := []adwToggleOption{
				level(config.ContrastHard, locales.AppearanceContrastHard),
				level(config.ContrastStandard, locales.AppearanceContrastMedium),
				level(config.ContrastSoft, locales.AppearanceContrastSoft),
			}
			anyVariant = append(anyVariant, selected)
			variantRows = append(variantRows, core.Show{
				When: selected,
				Then: func(cx *core.Scope) core.Node {
					return s.app.adwInlineToggleRow(cx, func() string { return locales.AppearanceVariant(cx) }, opts)
				},
			})
		}
	}
	// The Variant row hangs off the last scheme row with its own hairline,
	// so the list has no stray separator while it is hidden.
	last := len(schemeRows) - 1
	schemeRows[last] = core.View{
		Children: []core.Node{
			schemeRows[last],
			core.Show{
				When: func() bool {
					for _, v := range anyVariant {
						if v() {
							return true
						}
					}
					return false
				},
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						core.View{
							StyleFunc: func() core.Style {
								return core.Style{Height: core.Pt(1), Background: s.app.palette().Hairline}
							},
						},
						core.Group(variantRows),
					}
				},
			},
		},
	}

	accentSwatches := make([]core.Node, 0, len(theme.Accents))
	for _, ac := range theme.Accents {
		choice := ac
		labelFn := func() string { return accentLabel(cx, choice.ID) }
		swatchColor := func() core.Color {
			return PaletteFor(s.app.variant(dark()), contrast(), choice.ID).Accent
		}
		accentSwatches = append(accentSwatches, core.View{
			Role:      core.RoleRadio,
			Checked:   func() bool { return s.app.accentColor.Get() == choice.ID },
			LabelFunc: labelFn,
			Tooltip:   s.app.tooltipFunc(labelFn),
			OnPress:   func(core.PressEvent) { s.app.setAccentColor(choice.ID) },
			StyleFunc: func() core.Style {
				p := s.app.palette()
				return core.Style{
					Width:          core.Pt(26),
					Height:         core.Pt(26),
					CornerRadius:   999,
					Background:     swatchColor(),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Opacity: core.Alpha(0.85)},
					BorderWidth:    1,
					BorderColor:    p.Hairline,
				}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return s.app.accentColor.Get() == choice.ID },
					Then: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Check(),
							StyleFunc: func() core.Style {
								p := s.app.palette()
								fg := theme.OnColor(swatchColor(), p.Rail, p.Text)
								return core.Style{FontSize: 13, Color: fg}
							},
						}
					},
				},
			},
		})
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceMode(cx) }, nil,
				core.View{
					Style: core.Style{Padding: edgesXY(14, 12)},
					Children: []core.Node{
						s.app.adwToggleGroup(cx,
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceSystem(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceSystem },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceSystem) },
							},
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceLight(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceLight },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceLight) },
							},
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceDark(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceDark },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceDark) },
							},
						),
					},
				},
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceColorScheme(cx) }, nil,
				schemeRows...,
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceAccent(cx) }, nil,
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						Wrap:       core.Wrap,
						AlignItems: core.AlignCenter,
						Padding:    edgesXY(14, 12),
						Gap:        10,
					},
					Children: accentSwatches,
				},
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsChat(cx) }, nil,
				s.chatScaleRow(cx, "settings-chat-text-scale", func() string { return locales.SettingsChatTextScale(cx) },
					config.MinChatTextScale, config.MaxChatTextScale, config.ChatTextScaleStep,
					s.app.chatTextScalePct, s.app.setChatTextScale),
				s.chatScaleRow(cx, "settings-chat-image-scale", func() string { return locales.SettingsChatImageScale(cx) },
					config.MinChatImageScale, config.MaxChatImageScale, config.ChatImageScaleStep,
					s.app.chatImageScalePct, s.app.setChatImageScale),
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsSidebar(cx) }, nil,
				withTestID(
					s.app.adwSwitchRowFunc(
						cx,
						func() string { return locales.SettingsBackgroundAccountUnreadBadge(cx) },
						func() string { return locales.SettingsBackgroundAccountUnreadBadgeDesc(cx) },
						s.app.showBackgroundAccountUnreadBadge,
						nil,
						s.app.setShowBackgroundAccountUnreadBadge,
					),
					"settings-background-account-unread-badge",
				),
			),
		},
	}
}

func (s *settingsState) generalPage(cx *core.Scope) core.Node {
	langItem := func(lang string) core.Node {
		return s.app.adwContextMenuRadioItemFunc(
			nil,
			func() string { return s.app.languageDisplayName(cx, lang) },
			func() bool { return s.app.language.Get() == lang },
			func() { s.app.setLanguage(cx, lang) },
		)
	}
	langItems := []core.Node{langItem(""), s.app.adwContextMenuSeparator()}
	for _, lang := range locales.Catalog.Languages() {
		langItems = append(langItems, langItem(lang))
	}
	langTrigger := core.View{
		StyleFunc: func() core.Style {
			p := s.app.palette()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Width:          core.Pct(100),
				MinHeight:      core.Pt(48),
				Padding:        edgesXY(14, 10),
				Gap:            12,
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return s.app.languageDisplayName(cx, s.app.language.Get()) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FontSize:   14,
						FontWeight: core.FontWeightMedium,
						Color:      s.app.palette().Text,
					}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: s.app.palette().TextSecondary, FlexShrink: core.NoShrink}
				},
			},
		},
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.Language(cx) }, nil,
				s.app.adwDropdownMenu(
					core.Style{Width: core.Pct(100)},
					core.AlignEnd,
					func() string { return locales.Language(cx) },
					"settings-language-select",
					langTrigger,
					langItems...,
				),
				withTestID(
					s.app.adwActionRowFunc(
						cx,
						func() string { return locales.TranslationTitle(cx) },
						func() string { return s.translationSummary(cx) },
						adwRowTrailingIcon(core.Icon{
							SVG:       lucide.ChevronRight(),
							StyleFunc: func() core.Style { return core.Style{FontSize: 15, Color: s.app.palette().TextSecondary} },
						}),
						func() { s.pushSubpage("translation") },
					),
					"settings-translation-row",
				),
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupChat(cx) }, nil,
				withTestID(
					s.app.adwInlineToggleRow(cx, func() string { return locales.SettingsSendKey(cx) }, []adwToggleOption{
						{
							LabelFunc: func() string { return locales.SettingsSendKeyEnter(cx) },
							Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyEnter },
							OnPress:   func() { s.app.setSendKey(config.SendKeyEnter) },
						},
						{
							LabelFunc: func() string { return locales.SettingsSendKeyShiftEnter(cx) },
							Active:    func() bool { return s.app.sendKeyMode() == config.SendKeyShiftEnter },
							OnPress:   func() { s.app.setSendKey(config.SendKeyShiftEnter) },
						},
					}),
					"settings-send-key",
				),
			),
		},
	}
}

func (s *settingsState) chatScaleRow(cx *core.Scope, id string, title func() string, lo, hi, step int, value func() int, set func(int)) core.Node {
	a := s.app
	reset := a.adwIconButtonFunc(cx, lucide.RotateCcw, func() string { return locales.SettingsChatResetScale(cx) }, nil, func() { set(100) })
	reset.TestID = id + "-reset"
	reset.Role = core.RoleButton
	reset.Disabled = func() bool { return value() == 100 }
	percent := func(v float64) string { return fmt.Sprintf("%d%%", int(math.Round(v))) }
	return a.settingsAnchor(cx, title, core.View{
		Style: core.Style{Padding: edgesXY(14, 8)},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
				core.Text{ContentFunc: title, StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
				}},
				core.Text{ContentFunc: func() string { return percent(float64(value())) }, StyleFunc: func() core.Style {
					return core.Style{MinWidth: core.Pt(44), TextAlign: core.TextAlignRight, FontSize: 13.5, FontVariant: core.FontTabularNums, Color: a.palette().TextSecondary}
				}},
				reset,
			}},
			nsui.Slider{
				TestID:    id,
				Min:       float64(lo),
				Max:       float64(hi),
				Step:      float64(step),
				LabelFunc: title,
				ValueText: percent,
				Value:     func() float64 { return float64(value()) },
				OnChange:  func(v float64) { set(int(math.Round(v))) },
			},
		},
	}, true)
}
