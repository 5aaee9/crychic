// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

// loadingOverlaySpec describes an opaque, centered floating loading card shown
// when an asynchronous action (such as a /context jump, room restore, or
// profile/dialog fetch) takes longer than the instant threshold.
type loadingOverlaySpec struct {
	When     func() bool
	Label    func() string
	OnCancel func()
	TestID   string
}

func (a *App) floatingLoadingCard(cx *core.Scope, label func() string, testID string, onCancel func()) core.Node {
	cardChildren := []core.Node{
		core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(10),
			},
			Children: []core.Node{
				nsui.Spinner{
					Size:      uiPt(15),
					LineWidth: uiPt(2),
					Tint:      func() core.Color { return a.roles().TextSecondary },
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(13.5),
							FontWeight: core.FontWeightMedium,
							Color:      a.roles().Text,
						}
					},
				},
			},
		},
	}
	if onCancel != nil {
		cx.OnKey("escape", onCancel)
		cardChildren = append(cardChildren, core.View{
			TestID:  testID + "-cancel",
			Role:    core.RoleButton,
			OnPress: func(core.PressEvent) { onCancel() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Height:         core.Pt(uiPt(28)),
					Padding:        edgesXY(uiPt(14), 0),
					CornerRadius:   uiPt(7),
					Background:     p.Fill,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.FillStrong},
					Active:         &core.Style{Background: p.FillStronger},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.CommonCancel(cx) },
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(12.5),
							FontWeight: core.FontWeightSemibold,
							Color:      a.roles().Text,
						}
					},
				},
			},
		})
	}

	return core.View{
		TestID: testID,
		// Swallow presses inside the card so only outside presses cancel.
		OnPress: func(core.PressEvent) {},
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Column,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(16), uiPt(12)),
				CornerRadius: uiPt(10),
				BorderCurve:  core.BorderCurveContinuous,
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: p.Shadow}},
			}
		},
		Children: cardChildren,
	}
}

func (a *App) floatingLoadingOverlay(cx *core.Scope, spec loadingOverlaySpec) core.Node {
	return core.Show{
		When: spec.When,
		Then: func(overlayCx *core.Scope) core.Node {
			backdrop := core.View{
				TestID: spec.TestID + "-backdrop",
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					Left:           core.Pt(0),
					ZIndex:         20,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{a.floatingLoadingCard(overlayCx, spec.Label, spec.TestID, spec.OnCancel)},
			}
			if spec.OnCancel != nil {
				backdrop.OnPress = func(core.PressEvent) { spec.OnCancel() }
			} else {
				backdrop.PointerEvents = core.PointerEventsNone
			}
			return backdrop
		},
	}
}

// modalWithLoading pairs a popup modal with a delayed centered floating
// loading card so the popup stays hidden until its initial remote data arrives.
func (a *App) modalWithLoading(cx *core.Scope, popup core.Node, spec loadingOverlaySpec) core.Node {
	return core.View{
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position: core.Absolute,
			Top:      core.Pt(0),
			Right:    core.Pt(0),
			Bottom:   core.Pt(0),
			Left:     core.Pt(0),
			ZIndex:   20,
		},
		Children: []core.Node{
			popup,
			a.floatingLoadingOverlay(cx, spec),
		},
	}
}
