// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/theme"
)

// schemeSection picks the color scheme of each appearance: a grid of
// preview cards for the appearance being edited, which follows the one
// shown until the user picks the other.
func (s *settingsState) schemeSection(cx *core.Scope) core.Node {
	a := s.app
	editDark := core.NewSignal(cx, a.isDark())
	cx.Effect(func() {
		dark := a.isDark()
		cx.Untrack(func() { editDark.Set(dark) })
	})
	title := func() string { return locales.AppearanceColorScheme(cx) }

	// The system's request for more contrast holds the backgrounds hard.
	forced := func() bool { return a.look().HighContrast }
	level := func(c config.Contrast, label func(*core.Scope) string) adwToggleOption {
		return adwToggleOption{
			LabelFunc: func() string { return label(cx) },
			Active: func() bool {
				if forced() {
					return c == config.ContrastHard
				}
				return a.contrast.Get() == c
			},
			Disabled: forced,
			OnPress:  func() { a.setContrast(c) },
		}
	}

	// The cards are the edited appearance's, and change with it.
	schemeCards := core.Dynamic(func(cx *core.Scope) core.Node {
		dark := editDark.Get()
		families := a.activeSchemes().Families(dark)
		cards := make([]core.Node, 0, len(families)+1)
		for _, family := range families {
			cards = append(cards, s.schemeCard(cx, family, dark))
		}
		return core.View{
			Style: core.Style{
				Display:             core.DisplayGrid,
				GridTemplateColumns: "repeat(auto-fill, minmax(124px, 1fr))",
				AlignItems:          core.AlignStart,
				Gap:                 uiPt(14),
			},
			Children: append(cards, s.importSchemeCard(cx, dark)),
		}
	})
	levels := []adwToggleOption{
		level(config.ContrastSoft, locales.AppearanceContrastSoft),
		level(config.ContrastStandard, locales.AppearanceContrastMedium),
		level(config.ContrastHard, locales.AppearanceContrastHard),
	}
	return a.settingsAnchor(cx, title, core.View{
		Style: core.Style{Gap: uiPt(10)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(12), Margin: core.Edges{Left: uiPt(2)}},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FontSize: uiPt(13), FontWeight: core.FontWeightBold, Color: a.roles().Text}
						},
					},
					withTestID(a.adwInlineToggleGroup(cx, func() string { return locales.AppearanceSchemeFor(cx) },
						adwToggleOption{
							LabelFunc: func() string { return locales.AppearanceLight(cx) },
							Active:    func() bool { return !editDark.Get() },
							OnPress:   func() { editDark.Set(false) },
						},
						adwToggleOption{
							LabelFunc: func() string { return locales.AppearanceDark(cx) },
							Active:    editDark.Get,
							OnPress:   func() { editDark.Set(true) },
						},
					), "settings-scheme-appearance"),
				},
			},
			// A scheme settings.json sets shows as a locked row in place of the cards.
			core.Show{
				When: func() bool {
					if editDark.Get() {
						return a.settingLocked("appearance.dark_scheme")
					}
					return a.settingLocked("appearance.light_scheme")
				},
				Then: func(cx *core.Scope) core.Node {
					return a.adwBoxedList(cx, a.lockedSettingRow(cx, nil, func() string { return a.variant(editDark.Get()).Name }))
				},
				Else: func(cx *core.Scope) core.Node { return schemeCards },
			},
			s.schemeExampleHint(cx),
			a.adwBoxedList(cx, a.lockable(cx, "appearance.contrast", func() string { return locales.AppearanceContrast(cx) }, activeToggleLabel(levels),
				withTestID(a.adwInlineToggleRow(cx, func() string { return locales.AppearanceContrast(cx) }, levels), "settings-contrast"))),
		},
	}, false)
}

// schemeCard is one family's card: a miniature of the app in the family's
// variant for the edited appearance, its name, and a menu of its variants
// when it has several there.
func (s *settingsState) schemeCard(cx *core.Scope, family string, dark bool) core.Node {
	a := s.app
	members := a.activeSchemes().Members(family, dark)
	// variant is the variant the card stands for: the chosen one when it is
	// in this family, else the family's default.
	variant := func() theme.Variant {
		if v := a.variant(dark); v.Family == family {
			return v
		}
		return members[0]
	}
	selected := func() bool { return a.variant(dark).Family == family }
	name := func() string {
		if family == theme.SystemFamily {
			return locales.AppearanceSystem(cx)
		}
		if len(members) > 1 {
			return family
		}
		return variant().Name
	}
	roles := func() theme.Roles { return RolesFor(variant(), a.look()) }
	id := "scheme-card-" + theme.Slug(family)

	hovered := core.NewSignal(cx, false)
	card := core.View{
		OnMouseEnter: func(core.MouseEvent) { hovered.Set(true) },
		OnMouseLeave: func(core.MouseEvent) { hovered.Set(false) },
		Style:        core.Style{Gap: uiPt(6), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID:    id,
				Role:      core.RoleRadio,
				Checked:   selected,
				LabelFunc: name,
				OnPress:   func(core.PressEvent) { v := variant(); a.setScheme(v.Dark, v.ID) },
				StyleFunc: func() core.Style {
					p := a.roles()
					st := core.Style{
						Height:       core.Pt(uiPt(84)),
						CornerRadius: uiPt(10),
						BorderWidth:  uiPt(2),
						BorderColor:  p.Border,
						Overflow:     core.Hidden,
						Cursor:       core.CursorPointer,
						FocusVisible: &core.Style{OutlineWidth: uiPt(2), OutlineColor: p.Focus, OutlineOffset: uiPt(2)},
					}
					if selected() {
						st.BorderColor = p.Accent
					} else {
						st.Hover = &core.Style{BorderColor: p.TextSubtle}
					}
					return st
				},
				Children: []core.Node{schemePreview(roles)},
			},
			s.schemeCardLabel(cx, family, members, name, variant, hovered.Get),
		},
	}
	return a.adwContextMenu(
		core.Style{MinWidth: core.Pt(0)},
		nil,
		card,
		a.adwContextMenuItemFunc(lucide.Download, func() string { return locales.AppearanceExportScheme(cx) }, func() {
			a.exportScheme(cx, family, variant())
		}),
		a.adwContextMenuItemFunc(lucide.Send, func() string { return locales.AppearanceShareScheme(cx) }, func() {
			a.openShareScheme(cx, family, variant())
		}),
	)
}

// schemeCardLabel names a card's family, shows for a family with several
// variants in the edited appearance the current one as a menu of them, and
// for an imported family offers to remove it.
func (s *settingsState) schemeCardLabel(cx *core.Scope, family string, members []theme.Variant, name func() string, variant func() theme.Variant, hovered func() bool) core.Node {
	a := s.app
	nameText := core.Text{
		ContentFunc:   name,
		MaxLines:      1,
		EllipsizeMode: core.EllipsizeTail,
		StyleFunc: func() core.Style {
			return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
		},
	}
	// Keep a uniform 24pt title row so cards with or without an action button
	// align across each grid row.
	titleRow := func(trailing ...core.Node) core.Node {
		children := append([]core.Node{nameText}, trailing...)
		return core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(uiPt(24)), Gap: uiPt(4), Padding: core.Edges{Left: uiPt(2)}},
			Children: children,
		}
	}
	hasCustom := slices.ContainsFunc(a.schemes.Get().Variants, func(v theme.Variant) bool {
		return v.Family == family && v.Custom
	})
	row := titleRow()
	if hasCustom {
		label := func() string { return locales.AppearanceRemoveScheme(cx) }
		remove := core.View{
			TestID:    "scheme-remove-" + theme.Slug(family),
			Role:      core.RoleButton,
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			OnPress:   func(core.PressEvent) { a.removeScheme(cx, family) },
			StyleFunc: func() core.Style {
				p := a.roles()
				op := core.Alpha(1)
				if !touchInput(cx) && !hovered() {
					op = core.Alpha(0)
				}
				return core.Style{
					Width:          core.Pt(uiPt(24)),
					Height:         core.Pt(uiPt(24)),
					FlexShrink:     core.NoShrink,
					CornerRadius:   uiPt(6),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Opacity:        op,
					Hover:          &core.Style{Background: p.Hover, Opacity: core.Alpha(1)},
					Active:         &core.Style{Background: p.Active, Opacity: core.Alpha(1)},
					FocusVisible:   &core.Style{Opacity: core.Alpha(1), OutlineWidth: uiPt(2), OutlineColor: p.Focus, OutlineOffset: 1},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG:       lucide.Trash(),
					StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary} },
				},
			},
		}
		row = titleRow(remove)
	}
	if len(members) < 2 {
		return row
	}
	flavorLabel := func(v theme.Variant) string {
		switch v.ID {
		case theme.SystemDarkID:
			return locales.AppearanceSchemeSystemNormal(cx)
		case theme.SystemAMOLEDID:
			return locales.AppearanceSchemeSystemAmoled(cx)
		}
		if v.Flavor != "" {
			return v.Flavor
		}
		return v.Name
	}
	items := make([]core.Node, 0, len(members))
	for _, m := range members {
		items = append(items, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return flavorLabel(m) },
			func() bool { return a.variant(m.Dark).ID == m.ID },
			func() { a.setScheme(m.Dark, m.ID) },
		))
	}
	trigger := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(2),
				Padding:      edgesXY(uiPt(2), 1),
				CornerRadius: uiPt(4),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return flavorLabel(variant()) },
				MaxLines:    1,
				StyleFunc:   func() core.Style { return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted} },
			},
			core.Icon{
				SVG:       lucide.ChevronDown(),
				StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted} },
			},
		},
	}
	id := "scheme-variant-" + theme.Slug(family)
	return core.View{
		Style: core.Style{AlignItems: core.AlignStart},
		Children: []core.Node{
			row,
			core.View{
				Style:    core.Style{Padding: core.Edges{Left: uiPt(2)}},
				Children: []core.Node{a.adwDropdownMenu(core.Style{}, core.AlignStart, func() string { return locales.AppearanceVariant(cx) }, id, trigger, items...)},
			},
		},
	}
}

// schemeExampleHint tells the user where to get a color scheme template
// and saves a copy when its inline link is pressed.
func (s *settingsState) schemeExampleHint(cx *core.Scope) core.Node {
	a := s.app
	const exampleToken = "\x00example\x00"
	linkLabel := func() string { return locales.AppearanceSchemeExampleLink(cx) }
	link := &core.View{
		TestID:    "scheme-import-example",
		Role:      core.RoleLink,
		LabelFunc: linkLabel,
		OnPress:   func(core.PressEvent) { a.saveExampleScheme(cx) },
		StyleFunc: func() core.Style {
			return core.Style{
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Opacity: core.Alpha(0.82)},
				FocusVisible: &core.Style{OutlineWidth: uiPt(2), OutlineColor: a.roles().Focus, OutlineOffset: uiPt(2)},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: linkLabel,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:       uiPt(12),
						LineHeight:     uiPt(18),
						Color:          a.roles().Accent,
						TextDecoration: core.TextDecorationUnderline,
					}
				},
			},
		},
	}
	return core.Text{
		TestID: "scheme-import-hint",
		SpansFunc: func() []core.Span {
			before, after, found := strings.Cut(locales.AppearanceSchemeExampleHint(cx, exampleToken), exampleToken)
			if !found {
				return []core.Span{{Content: before}}
			}
			var spans []core.Span
			if before != "" {
				spans = append(spans, core.Span{Content: before})
			}
			spans = append(spans, core.Span{
				Content:    linkLabel(),
				Style:      core.Style{VerticalAlign: core.VerticalAlignBaseline},
				Attachment: link,
			})
			if after != "" {
				spans = append(spans, core.Span{Content: after})
			}
			return spans
		},
		StyleFunc: func() core.Style {
			return core.Style{
				FontSize:   uiPt(12),
				LineHeight: uiPt(18),
				Color:      a.roles().TextMuted,
				Margin:     core.Edges{Left: uiPt(2)},
			}
		},
	}
}

// importSchemeCard imports a scheme file: a card the size of the others,
// in a neutral fill, with a plus over its label.
func (s *settingsState) importSchemeCard(cx *core.Scope, dark bool) core.Node {
	a := s.app
	label := func() string { return locales.AppearanceImportScheme(cx) }
	return core.View{
		Style: core.Style{Gap: uiPt(6), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID:    "scheme-import",
				Role:      core.RoleButton,
				LabelFunc: label,
				OnPress:   func(core.PressEvent) { a.pickSchemeFile(cx, dark) },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Height:         core.Pt(uiPt(84)),
						CornerRadius:   uiPt(10),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Cursor:         core.CursorPointer,
						Background:     p.Hover,
						Hover:          &core.Style{Background: p.Active},
						FocusVisible:   &core.Style{OutlineWidth: uiPt(2), OutlineColor: p.Focus, OutlineOffset: uiPt(2)},
					}
				},
				Children: []core.Node{core.Icon{SVG: lucide.Plus(), StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(20), Color: a.roles().TextSecondary}
				}}},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(uiPt(24)), Padding: core.Edges{Left: uiPt(2)}},
				Children: []core.Node{core.Text{ContentFunc: label, MaxLines: 1, EllipsizeMode: core.EllipsizeTail, StyleFunc: func() core.Style {
					return core.Style{FlexShrink: core.Shrink(1), FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().TextSecondary}
				}}},
			},
		},
	}
}

// schemePreview draws a miniature of the app in roles: the rail, the room
// list with a selected room and an unread badge, and two messages over the
// composer.
func schemePreview(roles func() theme.Roles) core.Node {
	fill := func(c func(theme.Roles) core.Color, st core.Style) core.Node {
		return core.View{StyleFunc: func() core.Style { st.Background = c(roles()); return st }}
	}
	bar := func(c func(theme.Roles) core.Color, width float32) core.Node {
		return fill(c, core.Style{Width: core.Pct(width), Height: core.Pt(uiPt(4)), CornerRadius: uiPt(2)})
	}
	subtle := func(r theme.Roles) core.Color { return r.TextSubtle }
	message := func(identity int, width float32) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, Gap: uiPt(5)},
			Children: []core.Node{
				fill(func(r theme.Roles) core.Color { return r.Identity[identity] }, core.Style{Width: core.Pt(uiPt(8)), Height: core.Pt(uiPt(8)), CornerRadius: uiPt(4), FlexShrink: core.NoShrink}),
				core.View{
					Style: core.Style{FlexGrow: 1, Gap: uiPt(3)},
					Children: []core.Node{
						bar(func(r theme.Roles) core.Color { return r.Identity[identity] }, 35),
						bar(func(r theme.Roles) core.Color { return r.TextMuted }, width),
					},
				},
			},
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100), CornerRadius: uiPt(8), Overflow: core.Hidden},
		Children: []core.Node{
			fill(func(r theme.Roles) core.Color { return r.Rail }, core.Style{Width: core.Pct(9)}),
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(30), Padding: core.All(uiPt(6)), Gap: uiPt(6), Background: roles().Sidebar}
				},
				Children: []core.Node{
					bar(subtle, 70),
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(3), Padding: core.All(uiPt(3)), Margin: core.Edges{Left: uiPt(-3), Right: uiPt(-3)}, CornerRadius: uiPt(3), Background: roles().Active}
						},
						Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{bar(func(r theme.Roles) core.Color { return r.Text }, 90)}},
							fill(func(r theme.Roles) core.Color { return r.Accent }, core.Style{Width: core.Pt(uiPt(5)), Height: core.Pt(uiPt(5)), CornerRadius: uiPt(3), FlexShrink: core.NoShrink}),
						},
					},
					bar(subtle, 55),
					bar(subtle, 62),
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, Padding: core.All(uiPt(7)), Gap: uiPt(7), JustifyContent: core.JustifySpaceBetween, Background: roles().View}
				},
				Children: []core.Node{
					message(0, 80),
					message(3, 60),
					fill(func(r theme.Roles) core.Color { return r.Field }, core.Style{Height: core.Pt(uiPt(10)), CornerRadius: uiPt(4)}),
				},
			},
		},
	}
}
