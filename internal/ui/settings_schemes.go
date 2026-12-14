// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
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

	families := theme.Families()
	cards := make([]core.Node, 0, len(families))
	for _, family := range families {
		cards = append(cards, s.schemeCard(cx, family, editDark.Get))
	}
	edited := func() theme.Variant { return a.variant(editDark.Get()) }
	level := func(c config.Contrast, label func(*core.Scope) string) adwToggleOption {
		return adwToggleOption{
			LabelFunc: func() string { return label(cx) },
			Active:    func() bool { return a.contrast.Get() == c },
			OnPress:   func() { a.setContrast(c) },
		}
	}

	return a.settingsAnchor(cx, title, core.View{
		Style: core.Style{Gap: 10},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, Margin: core.Edges{Left: 2}},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FontSize: 13, FontWeight: core.FontWeightBold, Color: a.roles().Text}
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
			core.View{
				Style: core.Style{
					Display:             core.DisplayGrid,
					GridTemplateColumns: "repeat(auto-fill, minmax(124px, 1fr))",
					Gap:                 14,
				},
				Children: cards,
			},
			core.Show{
				When: func() bool { return edited().HasContrastLevels() },
				Then: func(cx *core.Scope) core.Node {
					return a.adwBoxedList(cx, withTestID(a.adwInlineToggleRow(cx, func() string { return locales.AppearanceContrast(cx) }, []adwToggleOption{
						level(config.ContrastSoft, locales.AppearanceContrastSoft),
						level(config.ContrastStandard, locales.AppearanceContrastMedium),
						level(config.ContrastHard, locales.AppearanceContrastHard),
					}), "settings-contrast"))
				},
			},
		},
	}, false)
}

// schemeCard is one family's card: a miniature of the app in the family's
// variant for the edited appearance, its name, and a menu of its variants
// when it has several there.
func (s *settingsState) schemeCard(cx *core.Scope, family string, editDark func() bool) core.Node {
	a := s.app
	// variant is the variant the card stands for: the chosen one when it is
	// in this family, else the family's default.
	variant := func() theme.Variant {
		d := editDark()
		if v := a.variant(d); v.Family == family {
			return v
		}
		return theme.Members(family, d)[0]
	}
	selected := func() bool { return a.variant(editDark()).Family == family }
	several := func() bool { return len(theme.Members(family, editDark())) > 1 }
	name := func() string {
		if several() {
			return family
		}
		return variant().Name
	}
	roles := func() theme.Roles { return RolesFor(variant(), a.contrast.Get(), a.accentColor.Get()) }
	id := "scheme-card-" + strings.ReplaceAll(strings.ToLower(family), " ", "-")

	return core.View{
		Style: core.Style{Gap: 6, MinWidth: core.Pt(0)},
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
						Height:        core.Pt(84),
						CornerRadius:  10,
						Cursor:        core.CursorPointer,
						OutlineOffset: 2,
						FocusVisible:  &core.Style{OutlineWidth: 2, OutlineColor: p.Focus},
					}
					if selected() {
						st.OutlineWidth, st.OutlineColor = 2, p.Accent
					} else {
						st.Hover = &core.Style{OutlineWidth: 2, OutlineColor: p.Border}
					}
					return st
				},
				Children: []core.Node{schemePreview(roles)},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				d := editDark()
				return s.schemeCardLabel(cx, family, d, name, variant)
			}),
		},
	}
}

// schemeCardLabel names a card's family, and for a family with several
// variants in the edited appearance shows the current one as a menu of them.
func (s *settingsState) schemeCardLabel(cx *core.Scope, family string, dark bool, name func() string, variant func() theme.Variant) core.Node {
	a := s.app
	nameText := core.Text{
		ContentFunc: name,
		MaxLines:    1,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: a.roles().Text}
		},
	}
	members := theme.Members(family, dark)
	if len(members) < 2 {
		return core.View{Style: core.Style{Padding: core.Edges{Left: 2}}, Children: []core.Node{nameText}}
	}
	items := make([]core.Node, 0, len(members))
	for _, m := range members {
		items = append(items, a.adwContextMenuRadioItemFunc(
			nil,
			func() string { return m.Flavor },
			func() bool { return a.variant(dark).ID == m.ID },
			func() { a.setScheme(m.Dark, m.ID) },
		))
	}
	trigger := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          2,
				Padding:      edgesXY(2, 1),
				CornerRadius: 4,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return variant().Flavor },
				MaxLines:    1,
				StyleFunc:   func() core.Style { return core.Style{FontSize: 12, Color: a.roles().TextMuted} },
			},
			core.Icon{
				SVG:       lucide.ChevronDown(),
				StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: a.roles().TextMuted} },
			},
		},
	}
	id := "scheme-variant-" + strings.ReplaceAll(strings.ToLower(family), " ", "-")
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 2}, AlignItems: core.AlignStart},
		Children: []core.Node{
			nameText,
			a.adwDropdownMenu(core.Style{}, core.AlignStart, func() string { return locales.AppearanceVariant(cx) }, id, trigger, items...),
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
		return fill(c, core.Style{Width: core.Pct(width), Height: core.Pt(4), CornerRadius: 2})
	}
	subtle := func(r theme.Roles) core.Color { return r.TextSubtle }
	message := func(identity int, width float32) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, Gap: 5},
			Children: []core.Node{
				fill(func(r theme.Roles) core.Color { return r.Identity[identity] }, core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink}),
				core.View{
					Style: core.Style{FlexGrow: 1, Gap: 3},
					Children: []core.Node{
						bar(func(r theme.Roles) core.Color { return r.Identity[identity] }, 35),
						bar(func(r theme.Roles) core.Color { return r.TextMuted }, width),
					},
				},
			},
		}
	}
	return core.View{
		Style: core.Style{Direction: core.Row, Width: core.Pct(100), Height: core.Pct(100), CornerRadius: 10, Overflow: core.Hidden},
		Children: []core.Node{
			fill(func(r theme.Roles) core.Color { return r.Rail }, core.Style{Width: core.Pct(9)}),
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{Width: core.Pct(30), Padding: core.All(6), Gap: 6, Background: roles().Sidebar}
				},
				Children: []core.Node{
					bar(subtle, 70),
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, Padding: core.All(3), Margin: core.Edges{Left: -3, Right: -3}, CornerRadius: 3, Background: roles().Active}
						},
						Children: []core.Node{
							core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{bar(func(r theme.Roles) core.Color { return r.Text }, 90)}},
							fill(func(r theme.Roles) core.Color { return r.Accent }, core.Style{Width: core.Pt(5), Height: core.Pt(5), CornerRadius: 3, FlexShrink: core.NoShrink}),
						},
					},
					bar(subtle, 55),
					bar(subtle, 62),
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, Padding: core.All(7), Gap: 7, JustifyContent: core.JustifySpaceBetween, Background: roles().View}
				},
				Children: []core.Node{
					message(0, 80),
					message(3, 60),
					fill(func(r theme.Roles) core.Color { return r.Field }, core.Style{Height: core.Pt(10), CornerRadius: 4}),
				},
			},
		},
	}
}
