// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

// adwTitledToggleRow renders a boxed-list row with a title above a
// full-width toggle group. Use it when titles or option labels are long.
func (a *App) adwTitledToggleRow(cx *core.Scope, title func() string, opts []adwToggleOption) core.Node {
	return a.settingsAnchor(cx, title, core.View{
		LabelFunc: title,
		Style:     core.Style{Padding: edgesXY(uiPt(14), uiPt(12)), Gap: uiPt(8)},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
				},
			},
			a.adwToggleGroup(cx, opts...),
		},
	}, true)
}

// adwInlineToggleRow renders a boxed-list row with a title and an inline
// toggle group at its end. Use it only for groups whose rows all fit on one
// line at the usual container width, so sibling rows share one layout; on
// narrower containers the toggle group wraps under the title.
func (a *App) adwInlineToggleRow(cx *core.Scope, title func() string, opts []adwToggleOption) core.Node {
	return a.settingsAnchor(cx, title, core.View{
		LabelFunc: title,
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			MinHeight:      core.Pt(uiPt(52)),
			Padding:        edgesXY(uiPt(14), uiPt(10)),
			ColumnGap:      uiPt(12),
			RowGap:         uiPt(8),
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
				},
			},
			a.adwInlineToggleGroup(cx, title, opts...),
		},
	}, true)
}

// adwButtonKind selects a Libadwaita button style class.
type adwButtonKind uint8

const (
	adwButtonRegular adwButtonKind = iota
	adwButtonSuggested
	adwButtonDestructive
	adwButtonFlat
)

func (k adwButtonKind) variant() nsui.ButtonVariant {
	switch k {
	case adwButtonSuggested:
		return nsui.ButtonPrimary
	case adwButtonDestructive:
		return nsui.ButtonDanger
	case adwButtonFlat:
		return nsui.ButtonGhost
	}
	return nsui.ButtonSecondary
}

// adwHairline renders a 1px horizontal divider inside a boxed list.
func (a *App) adwHairline() core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Height:     core.Pt(1),
				Background: a.roles().Hairline,
			}
		},
	}
}

// adwBoxedList renders a GNOME HIG .boxed-list container with 1px internal hairlines.
func (a *App) adwBoxedList(cx *core.Scope, rows ...core.Node) core.Node {
	children := make([]core.Node, 0, len(rows)*2)
	for i, r := range rows {
		if r == nil {
			continue
		}
		if len(children) > 0 {
			children = append(children, a.adwHairline())
		}
		children = append(children, r)
		_ = i
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Background:   p.Card,
				CornerRadius: uiPt(12),
				BorderWidth:  1,
				BorderColor:  p.Border,
				Overflow:     core.Hidden,
			}
		},
		Children: children,
	}
}

// adwPreferencesGroupFunc renders an AdwPreferencesGroup whose heading and
// description update reactively (e.g. on language changes).
func (a *App) adwPreferencesGroupFunc(cx *core.Scope, title, description func() string, rows ...core.Node) core.Node {
	var children []core.Node
	if title != nil {
		children = append(children, core.Text{
			ContentFunc: title,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize:   uiPt(13),
					FontWeight: core.FontWeightBold,
					Color:      a.roles().Text,
					Margin:     core.Edges{Left: uiPt(2), Bottom: uiPt(2)},
				}
			},
		})
	}
	if description != nil {
		children = append(children, core.Text{
			ContentFunc: description,
			StyleFunc: func() core.Style {
				return core.Style{
					FontSize: uiPt(12),
					Color:    a.roles().TextMuted,
					Margin:   core.Edges{Left: uiPt(2), Bottom: uiPt(6)},
				}
			},
		})
	}
	children = append(children, a.adwBoxedList(cx, rows...))
	return a.settingsAnchor(cx, title, core.View{
		Style:    core.Style{Gap: uiPt(6)},
		Children: children,
	}, false)
}

// adwEntryRowFunc renders an AdwEntryRow with reactive title and placeholder.
func (a *App) adwEntryRowFunc(cx *core.Scope, title, placeholder func() string, sig *core.Signal[string], password bool, onSubmit func()) core.Node {
	return a.adwEntryRowWithSuffixFunc(cx, title, placeholder, sig, password, onSubmit, nil)
}

// adwEntryRowWithSuffixFunc renders a GNOME HIG AdwEntryRow with reactive title,
// placeholder, and an optional trailing widget (such as a submit button or
// in-place spinner). Clicking anywhere on the row focuses the input.
func (a *App) adwEntryRowWithSuffixFunc(cx *core.Scope, title, placeholder func() string, sig *core.Signal[string], password bool, onSubmit func(), suffix core.Node) core.Node {
	revealed := core.NewSignal(cx, false)
	inputRef := new(core.Ref)

	children := []core.Node{
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(11.5),
							FontWeight: core.FontWeightMedium,
							Color:      a.roles().TextMuted,
						}
					},
				},
				a.adwTextInputMenu(cx, textInputMenuOptions{
					Ref: inputRef,
				}, core.Input{
					Ref:             inputRef,
					Value:           sig.Get,
					PlaceholderFunc: placeholder,
					MaskedFunc:      func() bool { return password && !revealed.Get() },
					OnChange:        func(s string) { sig.Set(s) },
					OnSubmit:        func(string) { onSubmit() },
					StyleFunc: func() core.Style {
						return core.Style{
							Height:   core.Pt(uiPt(24)),
							FontSize: uiPt(14),
							Color:    a.roles().Text,
						}
					},
				}),
			},
		},
	}
	if password {
		children = append(children, core.View{
			OnPress: func(core.PressEvent) { revealed.Set(!revealed.Get()) },
			StyleFunc: func() core.Style {
				return core.Style{
					Width:          core.Pt(uiPt(30)),
					Height:         core.Pt(uiPt(30)),
					CornerRadius:   uiPt(7),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: a.roles().Active},
				}
			},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					ic := lucide.Eye()
					if revealed.Get() {
						ic = lucide.EyeOff()
					}
					return core.Icon{
						SVG: ic,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
						},
					}
				}),
			},
		})
	}
	if suffix != nil {
		children = append(children, suffix)
	}

	return a.settingsAnchor(cx, title, core.View{
		NoFocus: true,
		OnPress: func(core.PressEvent) { inputRef.Focus() },
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				MinHeight:  core.Pt(uiPt(54)),
				Padding:    core.Edges{Left: uiPt(14), Right: uiPt(10), Top: uiPt(7), Bottom: uiPt(7)},
				Gap:        uiPt(8),
				Hover:      &core.Style{Background: a.roles().Hover},
				Transition: motionTransitionBg(),
			}
		},
		Children: children,
	}, true)
}

// adwActionRow renders a GNOME HIG AdwActionRow inside a boxed list.
func (a *App) adwActionRow(cx *core.Scope, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, nil, func() string { return title }, subtitle, suffix, onPress)
}

// adwActionRowWithPrefix renders a GNOME HIG AdwActionRow with an optional
// leading prefix widget (e.g. an icon or thumbnail preview) before the title
// and subtitle column.
func (a *App) adwActionRowWithPrefix(cx *core.Scope, prefix core.Node, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, prefix, func() string { return title }, subtitle, suffix, onPress)
}

// adwActionRowFunc renders an AdwActionRow with a reactive title.
func (a *App) adwActionRowFunc(cx *core.Scope, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwActionRowWithPrefixFunc(cx, nil, title, subtitle, suffix, onPress)
}

// adwActionRowWithPrefixFunc renders an AdwActionRow with an optional leading
// prefix widget and a reactive title.
func (a *App) adwActionRowWithPrefixFunc(cx *core.Scope, prefix core.Node, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	children := make([]core.Node, 0, 3)
	if prefix != nil {
		children = append(children, prefix)
	}
	children = append(children,
		core.View{
			Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(14),
							FontWeight: core.FontWeightMedium,
							Color:      a.roles().Text,
						}
					},
				},
				core.Show{
					When: func() bool { return subtitle != nil && subtitle() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.Text{
							ContentFunc: subtitle,
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize: uiPt(12),
									Color:    a.roles().TextMuted,
								}
							},
						}
					},
				},
			},
		},
		suffix,
	)
	v := core.View{
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(uiPt(52)),
				Padding:        edgesXY(uiPt(14), uiPt(10)),
				Gap:            uiPt(12),
			}
			if onPress != nil {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Background: a.roles().Hover}
				st.Transition = motionTransitionBg()
			}
			return st
		},
		Children: children,
	}
	if onPress != nil {
		v.OnPress = func(core.PressEvent) { onPress() }
	}
	return a.settingsAnchor(cx, title, v, true)
}

// adwMonoActionRow renders an adwActionRow whose subtitle is a monospace,
// single-line technical value (e.g. Matrix ID, homeserver URL, device ID, key).
func (a *App) adwMonoActionRow(cx *core.Scope, title string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	return a.adwMonoActionRowFunc(cx, func() string { return title }, subtitle, suffix, onPress)
}

// adwMonoActionRowFunc renders an adwMonoActionRow with a reactive title.
func (a *App) adwMonoActionRowFunc(cx *core.Scope, title func() string, subtitle func() string, suffix core.Node, onPress func()) core.Node {
	v := core.View{
		StyleFunc: func() core.Style {
			st := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				MinHeight:      core.Pt(uiPt(52)),
				Padding:        edgesXY(uiPt(14), uiPt(10)),
				Gap:            uiPt(12),
			}
			if onPress != nil {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Background: a.roles().Hover}
				st.Transition = motionTransitionBg()
			}
			return st
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						ContentFunc: title,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(14),
								FontWeight: core.FontWeightMedium,
								Color:      a.roles().Text,
							}
						},
					},
					core.Show{
						When: func() bool { return subtitle != nil && subtitle() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: subtitle,
								Selectable:  core.SelectableOn,
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontFamily: a.effectiveMonoFontFamily(),
										FontSize:   uiPt(12),
										Color:      a.roles().TextMuted,
									}
								},
							}
						},
					},
				},
			},
			suffix,
		},
	}
	if onPress != nil {
		v.OnPress = func(core.PressEvent) { onPress() }
	}
	return a.settingsAnchor(cx, title, v, true)
}

// adwPillButton renders a GNOME HIG .pill button sized to its label.
func (a *App) adwPillButton(cx *core.Scope, label func() string, kind adwButtonKind, onPress func()) core.Node {
	return a.adwPillButtonBusy(cx, label, kind, nil, onPress)
}

// adwPillButtonBusy is adwPillButton showing a spinner in place of a
// second press while busy returns true.
func (a *App) adwPillButtonBusy(cx *core.Scope, label func() string, kind adwButtonKind, busy func() bool, onPress func()) core.Node {
	return nsui.Button{
		TextFunc:  label,
		TextStyle: core.Style{FontSize: uiPt(14), FontWeight: core.FontWeightBold},
		Variant:   kind.variant(),
		Size:      nsui.SizeLarge,
		Busy:      busy,
		Style:     core.Style{MinHeight: core.Pt(uiPt(38)), MinWidth: core.Pt(uiPt(140)), CornerRadius: uiPt(999), Cursor: core.CursorPointer, Disabled: &core.Style{Cursor: core.CursorDefault}},
		OnPress:   onPress,
	}
}

// adwCompactButton renders a standard inline Libadwaita button for action rows & dialog footers.
func (a *App) adwCompactButton(cx *core.Scope, label func() string, kind adwButtonKind, onPress func()) core.Node {
	return a.adwCompactButtonBusy(cx, label, kind, nil, nil, onPress)
}

func (a *App) adwCompactButtonDisabled(cx *core.Scope, label func() string, kind adwButtonKind, disabled func() bool, onPress func()) core.Node {
	return a.adwCompactButtonBusy(cx, label, kind, disabled, nil, onPress)
}

// adwCompactButtonBusy is adwCompactButton showing a spinner in place of a
// second press while busy returns true.
func (a *App) adwCompactButtonBusy(cx *core.Scope, label func() string, kind adwButtonKind, disabled, busy func() bool, onPress func()) core.Node {
	return nsui.Button{
		TextFunc:  label,
		TextStyle: core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold},
		Variant:   kind.variant(),
		Disabled:  disabled,
		Busy:      busy,
		Style:     core.Style{MinHeight: core.Pt(uiPt(34)), CornerRadius: uiPt(8), Cursor: core.CursorPointer, Disabled: &core.Style{Cursor: core.CursorDefault}},
		OnPress:   onPress,
	}
}

// adwCompactButtonToggle switches between two kinds of adwCompactButtonBusy,
// as nsui.Button's variant is fixed once built.
func (a *App) adwCompactButtonToggle(cx *core.Scope, label func() string, on func() bool, onKind, offKind adwButtonKind, disabled, busy func() bool, onPress func()) core.Node {
	return core.Show{
		When: on,
		Then: func(cx *core.Scope) core.Node {
			return a.adwCompactButtonBusy(cx, label, onKind, disabled, busy, onPress)
		},
		Else: func(cx *core.Scope) core.Node {
			return a.adwCompactButtonBusy(cx, label, offKind, disabled, busy, onPress)
		},
	}
}

// adwCloseButton renders the unified 32x32 close button with a persistent
// neutral Fill background that transitions to Danger on hover and press.
func (a *App) adwCloseButton(cx *core.Scope, onPress func()) core.Node {
	hovered := core.NewSignal(cx, false)
	pressed := core.NewSignal(cx, false)
	closeLabel := func() string { return locales.CommonClose(cx) }
	return core.View{
		LabelFunc: closeLabel,
		Tooltip:   a.tooltipFunc(closeLabel),
		HitSlop:   touchHitSlop(cx, 32),
		OnMouseEnter: func(core.MouseEvent) {
			hovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			hovered.Set(false)
			pressed.Set(false)
		},
		OnMouseDown: func(e core.MouseButtonEvent) {
			if a.backMouseButton(cx, e) {
				return
			}
			pressed.Set(true)
		},
		OnMouseUp: func(core.MouseButtonEvent) {
			pressed.Set(false)
		},
		OnPress: func(core.PressEvent) {
			hovered.Set(false)
			pressed.Set(false)
			if onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := p.Fill
			if pressed.Get() {
				bg = p.Active.Over(p.Danger)
			} else if hovered.Get() {
				bg = p.Danger
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(8),
				Background:     bg,
				FlexShrink:     core.NoShrink,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Transition:     motionTransitionBg(),
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.X(),
				StyleFunc: func() core.Style {
					p := a.roles()
					fg := p.Text
					if hovered.Get() || pressed.Get() {
						fg = p.OnAccent
					}
					return core.Style{FontSize: uiPt(15), Color: fg}
				},
			},
		},
	}
}

// adwFloatingBackButton renders a 32x32 back button with a persistent neutral
// Fill background so it stays legible when floating over immersive banners.
func (a *App) adwFloatingBackButton(cx *core.Scope, onPress func()) core.Node {
	hovered := core.NewSignal(cx, false)
	pressed := core.NewSignal(cx, false)
	backLabel := func() string { return locales.CommonBack(cx) }
	return core.View{
		LabelFunc: backLabel,
		Tooltip:   a.tooltipFunc(backLabel),
		HitSlop:   touchHitSlop(cx, 32),
		OnMouseEnter: func(core.MouseEvent) {
			hovered.Set(true)
		},
		OnMouseLeave: func(core.MouseEvent) {
			hovered.Set(false)
			pressed.Set(false)
		},
		OnMouseDown: func(e core.MouseButtonEvent) {
			if a.backMouseButton(cx, e) {
				return
			}
			pressed.Set(true)
		},
		OnMouseUp: func(core.MouseButtonEvent) {
			pressed.Set(false)
		},
		OnPress: func(core.PressEvent) {
			hovered.Set(false)
			pressed.Set(false)
			if onPress != nil {
				onPress()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := p.Fill
			if pressed.Get() {
				bg = p.Active
			} else if hovered.Get() {
				bg = p.Hover
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(8),
				Background:     bg,
				FlexShrink:     core.NoShrink,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Transition:     motionTransitionBg(),
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.ArrowLeft(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(15), Color: a.roles().Text}
				},
			},
		},
	}
}

// adwRowTrailingIcon centers a non-interactive trailing icon inside a 32x32
// slot so it aligns vertically with adwIconButton controls in sibling rows.
func adwRowTrailingIcon(icon core.Node) core.Node {
	return core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{icon},
	}
}

func (a *App) adwExternalLinkIcon() core.Node {
	return adwRowTrailingIcon(core.Icon{
		SVG: lucide.ExternalLink(),
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
		},
	})
}

// adwChevronIcon is the trailing chevron of a row that opens a dialog or page.
func (a *App) adwChevronIcon() core.Node {
	return adwRowTrailingIcon(core.Icon{
		SVG: lucide.ChevronRight(),
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(15), Color: a.roles().TextSubtle}
		},
	})
}

type adwToggleOption struct {
	Label     string
	LabelFunc func() string
	Active    func() bool
	// Disabled, when set and true, makes the segment insensitive.
	Disabled func() bool
	OnPress  func()
}

// adwToggleGroup renders a Libadwaita-style exclusive segmented toggle group
// (borderless translucent Active track with a Raised selected segment) whose
// segments share the full available width.
func (a *App) adwToggleGroup(cx *core.Scope, options ...adwToggleOption) core.Node {
	return a.adwToggleGroupNode(cx, nil, false, options)
}

// adwInlineToggleGroup renders a compact, content-sized toggle group for use
// inside a row (the inline AdwToggleGroup appearance), e.g. a variant picker
// in an AdwActionRow suffix.
func (a *App) adwInlineToggleGroup(cx *core.Scope, label func() string, options ...adwToggleOption) core.Node {
	return a.adwToggleGroupNode(cx, label, true, options)
}

func (a *App) adwToggleGroupNode(cx *core.Scope, label func() string, inline bool, options []adwToggleOption) core.Node {
	// Track inset and radii stay concentric: segment radius = track radius - inset.
	segHeight, segPadX, radius := core.Pt(uiPt(30)), uiPt(core.Points(8)), uiPt(core.Points(6))
	trackPad, trackRadius := uiPt(core.Points(3)), uiPt(core.Points(9))
	if inline {
		segHeight, segPadX = core.Pt(uiPt(28)), uiPt(12)
	}
	thumbMatchID := nextMotionMatchID("adw-toggle-thumb")
	activeIndex := func() int {
		for i, opt := range options {
			if opt.Active != nil && opt.Active() {
				return i
			}
		}
		return -1
	}
	prevIdx := core.Untracked(cx, activeIndex)
	cx.Effect(func() {
		idx := activeIndex()
		cx.Untrack(func() {
			if idx == prevIdx {
				return
			}
			prevIdx = idx
			if idx < 0 || cx.Env().ReduceMotion() {
				return
			}
			cx.AnimateLayout(motionIndicatorLayoutAnim())
		})
	})
	segs := make([]core.Node, 0, len(options))
	for _, opt := range options {
		o := opt
		isActive := func() bool { return o.Active != nil && o.Active() }
		segs = append(segs, core.View{
			Role:     core.RoleRadio,
			Checked:  o.Active,
			Disabled: o.Disabled,
			OnPress: func(core.PressEvent) {
				if o.OnPress == nil {
					return
				}
				if !core.Untracked(cx, isActive) {
					mobile.PlayHaptic(cx, mobile.HapticSelection)
				}
				o.OnPress()
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				active := isActive()
				st := core.Style{
					Position:       core.Relative,
					Height:         segHeight,
					Padding:        edgesXY(segPadX, 0),
					CornerRadius:   radius,
					Background:     core.Transparent,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Transition:     motionTransitionBg(),
				}
				if inline {
					st.FlexShrink = core.NoShrink
					st.MinWidth = core.Pt(uiPt(48))
				} else {
					st.FlexGrow = 1
					st.FlexShrink = core.Shrink(1)
					st.FlexBasis = core.Pt(0)
				}
				disabled := o.Disabled != nil && o.Disabled()
				if !active && !disabled {
					st.Hover = &core.Style{Background: p.Hover}
				}
				if disabled {
					// Libadwaita's insensitive opacity.
					st.Opacity = core.Alpha(0.5)
					st.Cursor = core.CursorDefault
				}
				return st
			},
			Children: []core.Node{
				core.Show{
					When: isActive,
					Then: func(*core.Scope) core.Node {
						return core.View{
							MatchID: thumbMatchID,
							StyleFunc: func() core.Style {
								p := a.roles()
								return core.Style{
									Position:      core.Absolute,
									Top:           core.Pt(0),
									Right:         core.Pt(0),
									Bottom:        core.Pt(0),
									Left:          core.Pt(0),
									CornerRadius:  radius,
									Background:    p.Raised,
									PointerEvents: core.PointerEventsNone,
									Shadows:       []core.BoxShadow{{Offset: core.Point{Y: 1}, Blur: uiPt(3), Color: p.Shadow}},
								}
							},
						}
					},
				},
				core.Text{
					Content:     o.Label,
					ContentFunc: o.LabelFunc,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.roles()
						active := o.Active != nil && o.Active()
						c := p.TextMuted
						w := core.FontWeightMedium
						if active {
							c = p.Text
							w = core.FontWeightBold
						}
						if inline {
							// Content-sized segments must not change width
							// with the selection, so both states share a weight.
							return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: c}
						}
						return core.Style{FontSize: uiPt(12.5), FontWeight: w, Color: c}
					},
				},
			},
		})
	}
	return core.View{
		Role:      core.RoleRadioGroup,
		LabelFunc: label,
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Direction:    core.Row,
				Gap:          uiPt(2),
				Padding:      core.All(trackPad),
				CornerRadius: trackRadius,
				Background:   p.Active,
			}
			if inline {
				st.FlexShrink = core.NoShrink
			}
			return st
		},
		Children: segs,
	}
}

// adwStatusPageFunc renders an AdwStatusPage with reactive title and description.
func (a *App) adwStatusPageFunc(cx *core.Scope, icon func() *core.SVG, title, description func() string) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(uiPt(36)),
			Gap:            uiPt(10),
		},
		Children: []core.Node{
			core.Icon{
				SVG: icon(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(48), Color: a.roles().TextFaint}
				},
			},
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(20),
						FontWeight: core.FontWeightBold,
						Color:      a.roles().Text,
						Margin:     core.Edges{Top: uiPt(6)},
					}
				},
			},
			core.Text{
				ContentFunc: description,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: uiPt(13.5),
						Color:    a.roles().TextMuted,
					}
				},
			},
		},
	}
}

func (a *App) adwMenuPopupStyle() core.Style {
	p := a.roles()
	return core.Style{
		MinWidth:     core.Pt(uiPt(184)),
		Padding:      core.All(uiPt(5)),
		CornerRadius: uiPt(10),
		Background:   p.Popover,
		BorderWidth:  1,
		BorderColor:  p.Border,
		Color:        p.Text,
		TextAlign:    core.TextAlignStart,
		FontFamily:   a.effectiveUIFontFamilyOverride(),
		Gap:          uiPt(2),
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
		Transition:   motionTransitionPopover(),
	}
}

// adwDropdownMenu renders a Libadwaita-styled press-triggered popover menu.
func (a *App) adwDropdownMenu(style core.Style, align core.Align, labelFunc func() string, testID string, trigger core.Node, items ...core.Node) base.Menu {
	if style.Cursor == core.CursorAuto {
		style.Cursor = core.CursorPointer
	}
	return base.Menu{
		Style:          style,
		Align:          align,
		Offset:         uiPt(4),
		Margin:         uiPt(8),
		LabelFunc:      labelFunc,
		TestID:         testID,
		StartingStyle:  menuEnterStyle(motionFromAbove),
		EndingStyle:    menuExitStyle(),
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        trigger,
		Children:       items,
	}
}

// adwComboRowFunc renders a GNOME HIG AdwComboRow inside a boxed list:
// a full-width press-triggered dropdown row showing the title on the left and
// the current selection plus a chevron on the right.
func (a *App) adwComboRowFunc(
	cx *core.Scope,
	title func() string,
	value func() string,
	disabled func() bool,
	testID string,
	items ...core.Node,
) core.Node {
	trigger := core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Width:          core.Pct(100),
				MinHeight:      core.Pt(uiPt(48)),
				Padding:        edgesXY(uiPt(14), uiPt(10)),
				Gap:            uiPt(12),
			}
			if disabled != nil && disabled() {
				st.Opacity = core.Alpha(0.5)
				st.PointerEvents = core.PointerEventsNone
			} else {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Background: p.Hover}
				st.Active = &core.Style{Background: p.Active}
			}
			return st
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(14),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().Text,
						FlexShrink: core.NoShrink,
					}
				},
			},
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
				},
				Children: []core.Node{
					core.Text{
						ContentFunc:   value,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(13.5),
								Color:      a.roles().TextMuted,
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
							}
						},
					},
					core.Icon{
						SVG: lucide.ChevronDown(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
						},
					},
				},
			},
		},
	}
	menu := a.adwDropdownMenu(core.Style{Width: core.Pct(100)}, core.AlignEnd, title, testID, trigger, items...)
	if disabled != nil {
		open := core.NewSignal(cx, false)
		menu.Open = func() bool { return !disabled() && open.Get() }
		menu.OnOpenChange = func(v bool, _ base.Reason) {
			if disabled() {
				open.Set(false)
				return
			}
			open.Set(v)
		}
	}
	return a.settingsAnchor(cx, title, menu, true)
}

// adwContextMenu renders a Libadwaita-styled right-click popover menu.
const touchDragHoldDelay = 400 * time.Millisecond

// dragActivation requires a long press before dragging on mobile/touch so
// direct finger movement scrolls or swipes instead of starting a reorder drag.
func dragActivation(cx *core.Scope) dragdrop.Activation {
	if isMobilePlatform(cx) {
		return dragdrop.AfterLongPress
	}
	return dragdrop.AfterMove
}

// attachTouchDragArmHaptic plays a long-press haptic when a touch-held
// dragdrop.Source arms for dragging (for sources without a context menu that
// already plays the long-press haptic).
func attachTouchDragArmHaptic(cx *core.Scope, view *core.View, delay time.Duration) {
	if delay <= 0 {
		delay = touchDragHoldDelay
	}
	const slop = core.Points(4)
	var origin core.Point
	var stopHold func() bool
	stop := func() {
		if stopHold != nil {
			stopHold()
			stopHold = nil
		}
	}
	cx.Cleanup(stop)
	prev := view.OnTouchCapture
	view.OnTouchCapture = func(e core.TouchEvent) {
		switch e.Phase {
		case core.TouchStart:
			stop()
			if len(e.Touches) == 1 {
				origin = e.Touches[0].PagePosition
				stopHold = cx.AfterFunc(delay, func() {
					stopHold = nil
					mobile.PlayHaptic(cx, mobile.HapticHeavy)
				})
			}
		case core.TouchMove:
			if stopHold != nil && len(e.Touches) == 1 {
				at := e.Touches[0].PagePosition
				dx, dy := at.X-origin.X, at.Y-origin.Y
				if dx*dx+dy*dy >= slop*slop {
					stop()
				}
			}
		case core.TouchEnd, core.TouchCancel:
			stop()
		}
		if prev != nil {
			prev(e)
		}
	}
}

func (a *App) adwContextMenu(style core.Style, onOpenChange func(bool, base.Reason), trigger core.Node, items ...core.Node) base.ContextMenu {
	var consumeOutside bool
	return base.ContextMenu{
		Style:               style,
		Offset:              uiPt(4),
		Margin:              uiPt(8),
		ConsumeOutsidePress: func() bool { return consumeOutside },
		OnOpenChange: func(open bool, reason base.Reason) {
			consumeOutside = open && reason == base.ReasonLongPress
			if open {
				if rcx := a.chatRootScope(); rcx != nil {
					mobile.PlayHaptic(rcx, mobile.HapticHeavy)
				}
			}
			if onOpenChange != nil {
				onOpenChange(open, reason)
			}
		},
		StartingStyle:  menuEnterStyle(motionFromAbove),
		EndingStyle:    menuExitStyle(),
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        trigger,
		Children:       items,
	}
}

// adwContextMenuRadioItemFunc renders a radio menu item with a reactive label.
// icon may be nil when items do not need a leading glyph.
func (a *App) adwContextMenuRadioItemFunc(icon func() *core.SVG, textFunc func() string, checked func() bool, onSelect func()) core.Node {
	return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemRadio, icon, textFunc, checked, onSelect)
}

// adwContextMenuCheckItemFunc renders a checkbox menu item with a reactive label.
func (a *App) adwContextMenuCheckItemFunc(textFunc func() string, checked func() bool, onSelect func()) core.Node {
	return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemCheckbox, nil, textFunc, checked, onSelect)
}

func (a *App) adwContextMenuCheckedItemFunc(role core.Role, icon func() *core.SVG, textFunc func() string, checked func() bool, onSelect func()) core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary}
			},
		})
	}
	children = append(children,
		core.Text{
			ContentFunc: textFunc,
			MaxLines:    1,
			StyleFunc: func() core.Style {
				return core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FontSize:   uiPt(13.5),
					Color:      a.roles().Text,
				}
			},
		},
		core.Icon{
			SVG: lucide.Check(),
			StyleFunc: func() core.Style {
				st := core.Style{FontSize: uiPt(14), Color: a.roles().Text, FlexShrink: core.NoShrink}
				if !checked() {
					st.Opacity = core.Alpha(0)
				}
				return st
			},
		},
	)
	return base.MenuItem{
		LabelFunc: textFunc,
		OnSelect:  onSelect,
		Checked:   checked,
		Role:      role,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(uiPt(32)),
				Padding:      edgesXY(uiPt(10), uiPt(4)),
				Gap:          uiPt(9),
				CornerRadius: uiPt(7),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
				Active:       &core.Style{Background: p.Active},
			}
		},
		Children: children,
	}
}

// adwContextMenuDestructiveItemFunc renders a destructive popover menu item with a reactive label.
func (a *App) adwContextMenuDestructiveItemFunc(icon func() *core.SVG, textFunc func() string, onSelect func()) core.Node {
	return base.MenuItem{
		LabelFunc: textFunc,
		OnSelect:  onSelect,
		StyleFunc: a.adwContextMenuItemStyle,
		Children:  a.adwContextMenuStyledChildren(icon, textFunc, true),
	}
}

func (a *App) adwContextMenuItemStyle() core.Style {
	p := a.roles()
	return core.Style{
		Direction:    core.Row,
		AlignItems:   core.AlignCenter,
		MinHeight:    core.Pt(uiPt(32)),
		Padding:      edgesXY(uiPt(10), uiPt(4)),
		Gap:          uiPt(9),
		CornerRadius: uiPt(7),
		Cursor:       core.CursorPointer,
		Hover:        &core.Style{Background: p.Hover},
		Active:       &core.Style{Background: p.Active},
		Disabled:     &core.Style{Opacity: core.Alpha(0.5), Cursor: core.CursorDefault},
	}
}

func (a *App) adwContextMenuStyledChildren(icon func() *core.SVG, textFunc func() string, destructive bool) []core.Node {
	var children []core.Node
	if icon != nil {
		children = append(children, core.Icon{
			SVGFunc: icon,
			StyleFunc: func() core.Style {
				p := a.roles()
				c := p.TextSecondary
				if destructive {
					c = p.Danger
				}
				return core.Style{
					FontSize:   uiPt(14),
					Color:      c,
					FlexShrink: core.NoShrink,
				}
			},
		})
	}
	return append(children, core.Text{
		ContentFunc:   textFunc,
		MaxLines:      1,
		EllipsizeMode: core.EllipsizeTail,
		StyleFunc: func() core.Style {
			p := a.roles()
			c := p.Text
			if destructive {
				c = p.Danger
			}
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				MinWidth:   core.Pt(0),
				FontSize:   uiPt(13.5),
				Color:      c,
			}
		},
	})
}

func (a *App) adwContextMenuItemChildren(icon func() *core.SVG, textFunc func() string) []core.Node {
	return a.adwContextMenuStyledChildren(icon, textFunc, false)
}

// adwContextMenuItemFunc renders a Libadwaita popover menu item with a reactive label.
func (a *App) adwContextMenuItemFunc(icon func() *core.SVG, textFunc func() string, onSelect func()) core.Node {
	return a.adwContextMenuItemDisabledFunc(icon, textFunc, nil, onSelect)
}

// adwContextMenuItemDisabledFunc renders a Libadwaita popover menu item that
// may be disabled while staying visible.
func (a *App) adwContextMenuItemDisabledFunc(icon func() *core.SVG, textFunc func() string, disabled func() bool, onSelect func()) core.Node {
	return base.MenuItem{
		LabelFunc: textFunc,
		Disabled:  disabled,
		OnSelect:  onSelect,
		StyleFunc: a.adwContextMenuItemStyle,
		Children:  a.adwContextMenuItemChildren(icon, textFunc),
	}
}

// adwContextMenuSubmenuFunc renders a Libadwaita cascading submenu trigger item
// with a trailing chevron and a matching sheet Back row for touch presentations.
func (a *App) adwContextMenuSubmenuFunc(
	cx *core.Scope,
	key string,
	icon func() *core.SVG,
	textFunc func() string,
	items ...core.Node,
) core.Node {
	triggerChildren := append(a.adwContextMenuItemChildren(icon, textFunc), core.Icon{
		SVG: lucide.ChevronRight(),
		StyleFunc: func() core.Style {
			return core.Style{
				FontSize:   uiPt(14),
				Color:      a.roles().TextSecondary,
				FlexShrink: core.NoShrink,
			}
		},
	})
	backRow := core.View{
		StyleFunc: a.adwContextMenuItemStyle,
		Children: []core.Node{
			core.Icon{
				SVG: lucide.ChevronLeft(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary, FlexShrink: core.NoShrink}
				},
			},
			core.Text{
				ContentFunc: func() string { return locales.CommonBack(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						FontSize:   uiPt(13.5),
						FontWeight: core.FontWeightMedium,
						Color:      a.roles().Text,
					}
				},
			},
		},
	}
	return base.Submenu{
		Key:            key,
		LabelFunc:      textFunc,
		StyleFunc:      a.adwContextMenuItemStyle,
		PopupStyleFunc: a.adwMenuPopupStyle,
		Trigger:        core.Group(triggerChildren),
		BackStyle:      core.Style{Width: core.Pct(100)},
		Back:           backRow,
		Children:       items,
	}
}

// adwContextMenuSplitRow places a primary menu item beside a compact secondary
// icon action separated by a subtle vertical hairline.
func (a *App) adwContextMenuSplitRow(
	cx *core.Scope,
	primaryIcon func() *core.SVG,
	primaryText func() string,
	primaryDestructive bool,
	onPrimary func(),
	secondaryIcon func() *core.SVG,
	secondaryText func() string,
	secondaryDestructive bool,
	onSecondary func(),
) core.Node {
	primary := base.MenuItem{
		LabelFunc: primaryText,
		OnSelect:  onPrimary,
		StyleFunc: func() core.Style {
			st := a.adwContextMenuItemStyle()
			st.FlexGrow = 1
			st.FlexShrink = core.Shrink(1)
			st.MinWidth = core.Pt(0)
			return st
		},
		Children: a.adwContextMenuStyledChildren(primaryIcon, primaryText, primaryDestructive),
	}
	divider := core.View{
		NoFocus: true,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:      core.Pt(1),
				Height:     core.Pt(uiPt(16)),
				Background: a.roles().Hairline,
				FlexShrink: core.NoShrink,
			}
		},
	}
	secondary := base.MenuItem{
		LabelFunc: secondaryText,
		Tooltip:   a.tooltipFunc(secondaryText),
		OnSelect:  onSecondary,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(7),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: secondaryIcon,
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if secondaryDestructive {
						c = p.Danger
					}
					return core.Style{FontSize: uiPt(14), Color: c, FlexShrink: core.NoShrink}
				},
			},
		},
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        uiPt(2),
		},
		Children: []core.Node{primary, divider, secondary},
	}
}

// adwAnchoredMenuItemFunc renders a menu item inside an anchored overlay menu
// that closes the given open signal before running onSelect.
func (a *App) adwAnchoredMenuItemFunc(open *core.Signal[bool], icon func() *core.SVG, textFunc func() string, onSelect func()) core.Node {
	return core.View{
		Role:      core.RoleMenuItem,
		LabelFunc: textFunc,
		OnPress: func(core.PressEvent) {
			open.Set(false)
			if onSelect != nil {
				onSelect()
			}
		},
		StyleFunc: func() core.Style {
			st := a.adwContextMenuItemStyle()
			st.Cursor = core.CursorPointer
			return st
		},
		Children: a.adwContextMenuItemChildren(icon, textFunc),
	}
}

// adwContextMenuHeading names the group of menu items below it.
func (a *App) adwContextMenuHeading(textFunc func() string) core.Node {
	return core.Text{
		ContentFunc: textFunc,
		MaxLines:    1,
		Role:        core.RoleHeader,
		StyleFunc: func() core.Style {
			return core.Style{
				FontSize:   uiPt(12),
				FontWeight: core.FontWeightBold,
				Color:      a.roles().TextSecondary,
				Padding:    edgesXY(uiPt(10), uiPt(4)),
			}
		},
	}
}

// adwContextMenuSeparator renders a subtle 1px horizontal divider inside a context menu.
func (a *App) adwContextMenuSeparator() core.Node {
	return base.MenuSeparator{
		StyleFunc: func() core.Style {
			return core.Style{
				Height:     core.Pt(1),
				Margin:     edgesXY(uiPt(8), uiPt(3)),
				Background: a.roles().Hairline,
			}
		},
	}
}

// inlineError reserves a fixed-height slot so appearing errors never shift the layout.
func (a *App) inlineError(errMsg *core.Signal[string]) core.Node {
	return core.View{
		Style: core.Style{
			MinHeight:      core.Pt(uiPt(20)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return errMsg.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: errMsg.Get,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:  uiPt(12.5),
								Color:     a.roles().Danger,
								TextAlign: core.TextAlignCenter,
							}
						},
					}
				},
			},
		},
	}
}

type adwAvatarStackItem struct {
	Key        string
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

// adwAvatarStack renders overlapping circular mini-avatars with an optional
// "+N" overflow pill badge, matching the read-receipt stack style.
func (a *App) adwAvatarStack(
	cx *core.Scope,
	items []adwAvatarStackItem,
	totalCount int,
	maxShown int,
	ringColor func() core.Color,
) core.Node {
	if maxShown <= 0 {
		maxShown = 3
	}
	shown := items
	if len(shown) > maxShown {
		shown = shown[:maxShown]
	}
	overflow := totalCount - len(shown)
	if len(items)-len(shown) > overflow {
		overflow = len(items) - len(shown)
	}

	children := make([]core.Node, 0, len(shown)+1)
	for i, it := range shown {
		item := it
		idx := i
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				marginLeft := core.Points(0)
				if idx > 0 {
					marginLeft = uiPt(-4)
				}
				rc := a.roles().Card
				if ringColor != nil {
					rc = ringColor()
				}
				return core.Style{
					Width:        core.Pt(uiPt(19)),
					Height:       core.Pt(uiPt(19)),
					CornerRadius: uiPt(999),
					BorderWidth:  uiPt(1.5),
					BorderColor:  rc,
					Margin:       core.Edges{Left: marginLeft},
					Overflow:     core.Hidden,
				}
			},
			Children: []core.Node{
				a.adwAvatar(
					cx,
					func() id.ContentURIString { return item.AvatarMXC },
					func() string { return item.Abbr },
					func() int { return item.ColorIndex },
					uiPt(16), uiPt(999), uiPt(9),
				),
			},
		})
	}
	if overflow > 0 {
		overflowText := fmt.Sprintf("+%d", overflow)
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Height:         core.Pt(uiPt(19)),
					Padding:        edgesXY(uiPt(6), 0),
					Margin:         core.Edges{Left: uiPt(4)},
					CornerRadius:   uiPt(999),
					Background:     p.Fill,
					BorderWidth:    1,
					BorderColor:    p.Border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			},
			Children: []core.Node{
				core.Text{
					Content: overflowText,
					StyleFunc: func() core.Style {
						return core.Style{
							Color:      a.roles().TextMuted,
							FontSize:   uiPt(10.5),
							FontWeight: core.FontWeightSemibold,
						}
					},
				},
			},
		})
	}
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			FlexShrink: core.NoShrink,
		},
		Children: children,
	}
}

const (
	adwSwitchWidth  core.Points = 46
	adwSwitchHeight core.Points = 26
	adwSwitchPad    core.Points = 3
	adwSwitchKnob   core.Points = adwSwitchHeight - 2*adwSwitchPad
	adwSwitchTravel core.Points = adwSwitchWidth - 2*adwSwitchPad - adwSwitchKnob
)

var adwSwitchTiming = core.TimingConfig{
	Duration: 200 * time.Millisecond,
	Easing:   core.Easing{Kind: core.EasingCubic, Mode: core.EaseModeInOut},
}

// adwSwitch renders a Libadwaita-style pill toggle switch with a circular
// shadowed knob and scheme track colors.
func (a *App) adwSwitch(cx *core.Scope, label func() string, checked, disabled func() bool, onChange func(bool)) core.Node {
	start := 0.0
	shown := checked != nil && core.Untracked(cx, checked)
	if shown {
		start = 1
	}
	t := core.NewAnimatedValue(cx, start)
	x := core.Interpolate(t, core.Interpolation{
		Input:  []float64{0, 1},
		Output: []float64{0, float64(uiPt(adwSwitchTravel))},
	})
	env := cx.Env()
	value := core.NewMemo(cx, func() bool {
		return checked != nil && checked()
	})
	cx.Effect(func() {
		next := value.Get()
		if next == shown {
			return
		}
		shown = next
		to := 0.0
		if next {
			to = 1
		}
		if env.ReduceMotion() {
			t.Set(to)
		} else {
			cx.StartAnimation(core.Timing(t, to, adwSwitchTiming), nil)
		}
	})

	handleChange := onChange
	if onChange != nil {
		handleChange = func(v bool) {
			mobile.PlayHaptic(cx, mobile.HapticSelection)
			onChange(v)
		}
	}
	return base.Switch{
		LabelFunc: label,
		Checked:   checked,
		Disabled:  disabled,
		OnChange:  handleChange,
		HitSlop:   core.All(uiPt(6)),
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				FlexShrink:   core.NoShrink,
				CornerRadius: uiPt(adwSwitchHeight / 2),
				FocusVisible: &core.Style{OutlineWidth: uiPt(2), OutlineColor: p.Focus, OutlineOffset: uiPt(2)},
			}
			if disabled != nil && disabled() {
				st.Opacity = core.Alpha(0.5)
			} else {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Opacity: core.Alpha(0.92)}
				st.Active = &core.Style{Opacity: core.Alpha(0.85)}
			}
			return st
		},
		TrackStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(adwSwitchWidth)),
				Height:       core.Pt(uiPt(adwSwitchHeight)),
				CornerRadius: uiPt(adwSwitchHeight / 2),
				Padding:      core.All(uiPt(adwSwitchPad)),
				Background:   p.FillStrong,
				Animated: &core.AnimatedStyle{
					Background: core.Interpolate(t, core.Interpolation{
						Input:  []float64{0, 1},
						Colors: []core.Color{p.FillStrong, p.Accent},
					}),
				},
			}
		},
		ThumbStyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:        core.Pt(uiPt(adwSwitchKnob)),
				Height:       core.Pt(uiPt(adwSwitchKnob)),
				CornerRadius: uiPt(adwSwitchKnob / 2),
				Background:   core.RGB(0xffffff),
				Shadows: []core.BoxShadow{
					{Offset: core.Point{X: 0, Y: 1}, Blur: uiPt(3), Color: p.Shadow},
				},
				Animated: &core.AnimatedStyle{
					TranslateX: x,
				},
			}
		},
	}
}

// adwSwitchRowFunc renders a GNOME HIG AdwSwitchRow inside a boxed list.
func (a *App) adwSwitchRowFunc(cx *core.Scope, title, subtitle func() string, checked, disabled func() bool, onChange func(bool)) core.Node {
	return a.adwActionRowFunc(cx, title, subtitle, a.adwSwitch(cx, title, checked, disabled, onChange), nil)
}

// adwRoleShieldBadge renders a compact monochrome shield icon for room admins
// (>= 100) and moderators (50–99), differentiated via its localized tooltip.
func (a *App) adwRoleShieldBadge(cx *core.Scope, levelFn func() int) core.Node {
	roleLabel := func() string {
		return formatPowerLevelRole(locales.For(cx), levelFn())
	}
	return core.View{
		LabelFunc: roleLabel,
		Tooltip:   a.tooltipFunc(roleLabel),
		StyleFunc: func() core.Style { return inlineBadgeStyle(levelFn() >= 50) },
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Shield(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(12),
						Color:      a.roles().TextMuted,
						FlexShrink: core.NoShrink,
					}
				},
			},
		},
	}
}

// inlineBadgeStyle keeps hidden badges mounted so recycled list cells toggle
// them instead of rebuilding them.
func inlineBadgeStyle(visible bool) core.Style {
	st := core.Style{
		AlignSelf:      core.AlignCenter,
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		FlexShrink:     core.NoShrink,
	}
	if !visible {
		st.Display = core.DisplayNone
	}
	return st
}

// adwMutedBadge renders a compact monochrome muted-message icon for members
// below the room's message send threshold.
func (a *App) adwMutedBadge(cx *core.Scope, mutedFn func() bool) core.Node {
	mutedLabel := func() string { return locales.RoleMuted(cx) }
	return core.View{
		LabelFunc: mutedLabel,
		Tooltip:   a.tooltipFunc(mutedLabel),
		StyleFunc: func() core.Style { return inlineBadgeStyle(mutedFn()) },
		Children: []core.Node{
			core.Icon{
				SVG: lucide.MessageSquareOff(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(12),
						Color:      a.roles().TextSubtle,
						FlexShrink: core.NoShrink,
					}
				},
			},
		},
	}
}

// withTestID tags a button built as a core.View for UI tests.
func withTestID(n core.Node, testID string) core.Node {
	switch v := n.(type) {
	case core.View:
		v.TestID = testID
		return v
	case base.ContextMenu:
		v.TestID = testID
		return v
	case nsui.Button:
		v.TestID = testID
		return v
	case core.Show:
		v.Then, v.Else = scopedTestID(v.Then, testID), scopedTestID(v.Else, testID)
		return v
	}
	return n
}

func scopedTestID(build func(*core.Scope) core.Node, testID string) func(*core.Scope) core.Node {
	if build == nil {
		return nil
	}
	return func(cx *core.Scope) core.Node { return withTestID(build(cx), testID) }
}

// adwEntrySaveSuffix is the trailing save button of an entry row. It shows a
// spinner while saving and appears only when the entry has unsaved changes.
func (a *App) adwEntrySaveSuffix(testID string, hasChanges, saving func() bool, onSave func()) core.Node {
	return core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			core.Show{
				When: saving,
				Then: func(cx *core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: hasChanges,
						Then: func(cx *core.Scope) core.Node {
							return withTestID(a.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.DetailsSaveChanges(cx) }, nil, onSave), testID)
						},
					}
				},
			},
		},
	}
}

func (a *App) adwSearchField(barCx *core.Scope, query *core.Signal[string], label, placeholder func() string, autofocus bool, onSubmit func(), setQuery func(string), padding core.Edges) core.Node {
	colors := nsui.ColorsOf(barCx)
	focused := core.NewSignal(barCx, false)
	inputRef := new(core.Ref)
	clearBtn := core.Show{
		When: func() bool { return query.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return base.Button{
				LabelFunc: func() string { return locales.PickerClearFilter(barCx) },
				Style: core.Style{
					Width:          core.Pt(uiPt(20)),
					Height:         core.Pt(uiPt(20)),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					CornerRadius:   uiPt(nsui.RadiusControl - 2),
					FlexShrink:     core.NoShrink,
					Cursor:         core.CursorPointer,
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Hover:        &core.Style{Background: colors.Hover()},
						Active:       &core.Style{Background: colors.Pressed()},
						FocusVisible: nsui.FocusRing(-1),
					}
				},
				OnPress:  func(core.PressEvent) { setQuery("") },
				Children: []core.Node{core.Icon{SVG: lucide.X(), StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(13), Color: colors.Muted()} }}},
			}
		},
	}
	searchInput := core.Input{
		Ref:             inputRef,
		AutoFocus:       autofocus,
		Value:           query.Get,
		PlaceholderFunc: placeholder,
		LabelFunc:       label,
		SubmitBehavior:  core.SubmitBehaviorSubmit,
		OnChange:        setQuery,
		OnSubmit: func(string) {
			if onSubmit != nil {
				onSubmit()
			}
		},
	}
	searchInput.OnFocus = func() { focused.Set(true) }
	searchInput.OnBlur = func() { focused.Set(false) }
	searchInput.Style = nsui.TypeBody.Merge(core.Style{
		FlexGrow:    1,
		FlexShrink:  core.Shrink(1),
		MinWidth:    core.Pt(0),
		Padding:     core.All(0),
		BorderWidth: 0,
		Background:  core.Transparent,
	})
	searchInput.StyleFunc = func() core.Style {
		return core.Style{
			Color:            colors.Text(),
			PlaceholderColor: colors.Faint(),
			CaretColor:       colors.Accent(),
			SelectionColor:   colors.Now().Selection,
		}
	}
	return a.adwTextInputMenu(barCx, textInputMenuOptions{
		Ref:   inputRef,
		Style: core.Style{FlexShrink: core.NoShrink},
	}, core.View{
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(6),
			Height:       core.Pt(uiPt(nsui.ButtonHeight + 4)),
			Margin:       padding,
			Padding:      core.Symmetric(0, uiPt(8)),
			CornerRadius: uiPt(nsui.RadiusControl),
			BorderWidth:  1,
			FlexShrink:   core.NoShrink,
			Transition: core.Transition{
				Duration:   motionMicro,
				Easing:     core.EaseOut,
				Properties: core.TransitionBackground | core.TransitionBorder,
			},
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				Background:  colors.Field(),
				BorderColor: colors.FieldBorder(),
				FocusWithin: &core.Style{BorderColor: colors.Accent()},
			}
			if !focused.Get() {
				st.Hover = &core.Style{BorderColor: nsui.Mix(colors.FieldBorder(), colors.Text(), 0.25)}
			}
			return st
		},
		Children: []core.Node{
			core.Icon{SVG: lucide.Search(), StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: colors.Muted()} }},
			searchInput,
			clearBtn,
		},
	})
}
