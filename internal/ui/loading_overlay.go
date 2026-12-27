// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

const (
	// loadingOverlayDelay keeps fast local/network fetches from flashing a
	// centered loading card.
	loadingOverlayDelay    = 400 * time.Millisecond
	loadingOverlayEnterDur = 180 * time.Millisecond
	loadingOverlayExitDur  = 140 * time.Millisecond
	// cardLoadHoldMax caps how long a user/room/server card waits for remote
	// metadata before opening with whatever has arrived so far.
	cardLoadHoldMax = 2500 * time.Millisecond
)

// loadingOverlaySpec describes an opaque, centered floating loading card shown
// when an asynchronous action (such as a /context jump, room restore, or
// profile/dialog fetch) takes longer than loadingOverlayDelay.
type loadingOverlaySpec struct {
	When     func() bool
	Label    func() string
	OnCancel func()
	TestID   string
	// Topmost renders in a topmost core.Overlay above all other popups/dialogs.
	Topmost bool
	// Immediate skips loadingOverlayDelay and the fade-in animation so the
	// loading card appears on the very first frame (e.g. over a blank room
	// background while restoring or hydrating).
	Immediate bool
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
				Animated:     anim,
			}
		},
		Children: cardChildren,
	}
}

type pendingLoadCancel struct {
	id     uint64
	cancel func()
}

func (a *App) registerPendingLoad(cancel func()) uint64 {
	a.pendingLoadsSeq++
	id := a.pendingLoadsSeq
	a.pendingLoads = append(a.pendingLoads, pendingLoadCancel{id: id, cancel: cancel})
	return id
}

func (a *App) unregisterPendingLoad(id uint64) {
	if id == 0 {
		return
	}
	for i, item := range a.pendingLoads {
		if item.id == id {
			a.pendingLoads = append(a.pendingLoads[:i], a.pendingLoads[i+1:]...)
			return
		}
	}
}

func (a *App) hasPendingLoadCancel() bool {
	return len(a.pendingLoads) > 0
}

func (a *App) cancelTopPendingLoad() bool {
	n := len(a.pendingLoads)
	if n == 0 {
		return false
	}
	item := a.pendingLoads[n-1]
	a.pendingLoads = a.pendingLoads[:n-1]
	if item.cancel != nil {
		item.cancel()
	}
	return true
}

func (a *App) cancelAllPendingLoads() {
	if len(a.pendingLoads) == 0 {
		return
	}
	pending := append([]pendingLoadCancel(nil), a.pendingLoads...)
	a.pendingLoads = a.pendingLoads[:0]
	for i := len(pending) - 1; i >= 0; i-- {
		if pending[i].cancel != nil {
			pending[i].cancel()
		}
	}
}

func (a *App) floatingLoadingOverlay(cx *core.Scope, spec loadingOverlaySpec) core.Node {
	visible := core.NewSignal(cx, false)
	var regID uint64
	unregister := func() {
		if regID != 0 {
			a.unregisterPendingLoad(regID)
			regID = 0
		}
	}
	cx.Cleanup(unregister)
	cx.Effect(func() {
		pending := spec.When()
		cx.Untrack(func() {
			unregister()
			if !pending {
				visible.Set(false)
				return
			}
			if spec.OnCancel != nil {
				regID = a.registerPendingLoad(spec.OnCancel)
			}
			if spec.Immediate {
				visible.Set(true)
				return
			}
			visible.Set(false)
			cx.AfterFunc(loadingOverlayDelay, func() { visible.Set(true) })
		})
	})

	mounted := core.NewSignal(cx, false)
	progress := core.NewAnimatedValue(cx, 0)
	cardAnim := &core.AnimatedStyle{
		Opacity: progress,
		Scale: core.Interpolate(progress, core.Interpolation{
			Input:  []float64{0, 1},
			Output: []float64{0.94, 1},
		}),
		TranslateY: core.Interpolate(progress, core.Interpolation{
			Input:  []float64{0, 1},
			Output: []float64{float64(uiPt(6)), 0},
		}),
	}

	cx.Effect(func() {
		show := visible.Get()
		cx.Untrack(func() {
			reduce := cx.Env().ReduceMotion()
			if show {
				mounted.Set(true)
				if reduce || spec.Immediate {
					progress.Set(1)
					return
				}
				cx.StartAnimation(core.Timing(progress, 1, core.TimingConfig{
					Duration: loadingOverlayEnterDur,
					Easing:   core.BezierEasing(snappyCurve),
				}), nil)
				return
			}
			if !mounted.GetUntracked() {
				return
			}
			if reduce {
				progress.Set(0)
				mounted.Set(false)
				return
			}
			cx.StartAnimation(core.Timing(progress, 0, core.TimingConfig{
				Duration: loadingOverlayExitDur,
				Easing:   core.BezierEasing(core.EaseOut),
			}), func(finished bool) {
				if finished {
					mounted.Set(false)
				}
			})
		})
	})

	return core.Show{
		When: mounted.Get,
		Then: func(overlayCx *core.Scope) core.Node {
			children := []core.Node{
				a.floatingLoadingCard(overlayCx, spec.Label, spec.TestID, spec.OnCancel, cardAnim),
			}
			backdrop := core.View{
				TestID: spec.TestID + "-backdrop",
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
					if spec.OnCancel == nil || !visible.Get() {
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
			if spec.Topmost {
				return core.Overlay{
					Topmost:       true,
					PointerEvents: core.PointerEventsBoxNone,
					Style: core.Style{
						Top:    core.Pt(0),
						Right:  core.Pt(0),
						Bottom: core.Pt(0),
						Left:   core.Pt(0),
					},
					Children: []core.Node{backdrop},
				}
			}
			return backdrop
		},
	}
}

// modalWithLoading pairs a popup modal with a delayed topmost centered
// floating loading card so the popup stays hidden until its initial remote
// data arrives and the loading card floats above any already-open popups.
func (a *App) modalWithLoading(cx *core.Scope, popup core.Node, spec loadingOverlaySpec) core.Node {
	spec.Topmost = true
	return core.Group{
		popup,
		a.floatingLoadingOverlay(cx, spec),
	}
}
