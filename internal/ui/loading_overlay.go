// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"

	"crychic/internal/theme"
)

const (
	// loadingOverlayDelay keeps fast local/network fetches from flashing a
	// centered loading card.
	loadingOverlayDelay = 300 * time.Millisecond
	// loadingOverlayRoomDelay is shorter, as an opened room leaves the chat
	// pane blank until its timeline shows, yet still long enough that a room
	// that restores within a few frames does not flash the card.
	loadingOverlayRoomDelay = 100 * time.Millisecond
)

// loadingDelay is how long a pending load waits before its loading card
// shows. The zero value suits most loads.
type loadingDelay uint8

const (
	// loadingDelayAction is for an action whose result opens over the
	// current view, such as a jump, a profile or a dialog.
	loadingDelayAction loadingDelay = iota
	// loadingDelayRoom is for a room being opened, whose pane is blank
	// meanwhile.
	loadingDelayRoom
)

func (d loadingDelay) duration() time.Duration {
	if d == loadingDelayRoom {
		return loadingOverlayRoomDelay
	}
	return loadingOverlayDelay
}

// loadingOverlaySpec describes an opaque, centered floating loading card shown
// when an asynchronous action (such as a /context jump, room restore, or
// profile/dialog fetch) takes longer than its Delay.
type loadingOverlaySpec struct {
	When     func() bool
	Label    func() string
	OnCancel func()
	TestID   string
	Delay    loadingDelay
}

func (a *App) floatingLoadingCard(cx *core.Scope, label func() string, testID string, onCancel func(), anim *core.AnimatedStyle) core.Node {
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
					Style: core.Style{
						FontSize:   uiPt(13.5),
						FontWeight: core.FontWeightMedium,
						Color:      theme.ColorText,
					},
				},
			},
		},
	}
	if onCancel != nil {
		cardChildren = append(cardChildren, core.View{
			TestID:  testID + "-cancel",
			Role:    core.RoleButton,
			OnPress: func(core.PressEvent) { onCancel() },
			Style: core.Style{
				Height:         core.Pt(uiPt(28)),
				Padding:        edgesXY(uiPt(14), 0),
				CornerRadius:   uiPt(7),
				Background:     theme.ColorFill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: theme.ColorFillStrong},
				Active:         &core.Style{Background: theme.ColorFillStronger},
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.CommonCancel(cx) },
					MaxLines:    1,
					Style: core.Style{
						FontSize:   uiPt(12.5),
						FontWeight: core.FontWeightMedium,
						Color:      theme.ColorText,
					},
				},
			},
		})
	}

	return core.View{
		TestID: testID,
		// Swallow presses inside the card so only outside presses cancel.
		OnPress: func(core.PressEvent) {},
		Style: core.Style{
			Direction:    core.Column,
			AlignItems:   core.AlignCenter,
			Gap:          uiPt(10),
			Padding:      edgesXY(uiPt(16), uiPt(12)),
			CornerRadius: uiPt(10),
			BorderCurve:  core.BorderCurveContinuous,
			Background:   theme.ColorPopover,
			BorderWidth:  1,
			BorderColor:  theme.ColorBorder,
			Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: theme.ColorShadow}},
			Animated:     anim,
		},
		Children: cardChildren,
	}
}

func (a *App) floatingLoadingOverlay(cx *core.Scope, spec loadingOverlaySpec) core.Node {
	visible := newDelayedFlag(cx, spec.Delay.duration(), spec.When)

	motion := floatingPillMotion()

	return animatedPresence(cx, visible.Get, motion, func(overlayCx *core.Scope, cardAnim *core.AnimatedStyle) core.Node {
		children := []core.Node{
			a.floatingLoadingCard(overlayCx, spec.Label, spec.TestID, spec.OnCancel, cardAnim),
		}
		backdrop := core.View{
			TestID:    spec.TestID + "-backdrop",
			InertFunc: func() bool { return !overlayCx.Present() },
			StyleFunc: func() core.Style {
				st := core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Right:          core.Pt(0),
					Bottom:         core.Pt(0),
					Left:           core.Pt(0),
					ZIndex:         20,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if spec.OnCancel == nil {
					st.PointerEvents = core.PointerEventsNone
				}
				return st
			},
			Children: children,
		}
		if spec.OnCancel != nil {
			backdrop.OnPress = func(core.PressEvent) {
				if visible.GetUntracked() {
					spec.OnCancel()
				}
			}
		}
		return backdrop
	})
}

// modalWithLoading pairs a popup modal with a delayed topmost centered
// floating loading card so the popup stays hidden until its initial remote
// data arrives and the loading card floats above any already-open popups.
func (a *App) modalWithLoading(cx *core.Scope, popup core.Node, spec loadingOverlaySpec) core.Node {
	// Back belongs to the request immediately, even before the card appears.
	return core.Group{
		popup,
		core.Overlay{
			Topmost: true,
			Closing: func() bool { return !spec.When() },
			OnCancel: func() {
				if cx.Env().KeyboardHeight() > 0 {
					cx.DismissKeyboard()
					return
				}
				spec.OnCancel()
			},
			PointerEvents: core.PointerEventsBoxNone,
			Style:         core.Style{Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
			Children:      []core.Node{a.floatingLoadingOverlay(cx, spec)},
		},
	}
}
