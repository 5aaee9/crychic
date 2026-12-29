// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"time"

	"crychic/internal/config"
	"crychic/internal/locales"

	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

const (
	emojiPanelFallbackMinH     core.Points = 280
	emojiPanelFallbackMaxH     core.Points = 360
	emojiPanelFallbackFraction float64     = 0.38
	emojiPanelSearchH          core.Points = 220
	emojiPanelExpandedFraction float64     = 0.78
	emojiPanelMinColClearance  core.Points = 128
	keyboardSettleDelay                    = 150 * time.Millisecond

	emojiPanelTopGap           core.Points = 4
	emojiPanelGrabberHitH      core.Points = 10
	emojiPanelGrabberW         core.Points = 32
	emojiPanelGrabberH         core.Points = 3.5
	emojiPanelFlickVelocity    float64     = 500
	emojiPanelDragThreshold    core.Points = 64
	emojiPanelMotionTime                   = 190 * time.Millisecond
	emojiPanelKeyboardFallback             = 260 * time.Millisecond
)

var emojiPanelKeyboardEasing = core.BezierEasing(core.Curve{X1: 0.2, Y1: 0, X2: 0, Y2: 1})

func emojiPanelKeyboardDuration(cx *core.Scope) time.Duration {
	d := core.Untracked(cx, cx.Env().KeyboardDuration)
	if d <= 0 {
		return emojiPanelKeyboardFallback
	}
	return d
}

func emojiPanelKeyboardAnimation(cx *core.Scope) core.LayoutAnimation {
	return core.LayoutAnimation{
		Update: &core.LayoutTransition{
			Curve:    core.LayoutKeyboard,
			Duration: emojiPanelKeyboardDuration(cx),
		},
	}
}

// emojiPanel is the mobile composer's emoji panel below the input.
//
// While replacing the keyboard, the panel is laid out at expandedH with
// Margin.Top = -(expandedH - collapsedH) on chat-composer, so every view's
// layout frame stays inside the window and the chat timeline never resizes
// during expand/collapse. sheetY translates chat-composer on the UI thread:
//   - 0           -> expanded
//   - delta       -> collapsed (matching keyboard height)
//   - expandedH   -> dismissed off-screen
type emojiPanel struct {
	open        *core.Signal[bool]
	closing     *core.Signal[bool]
	expanded    *core.Signal[bool]
	searchOpen  *core.Signal[bool]
	sheetY      *core.AnimatedValue
	composerOff *core.Signal[core.AnimatedNode]
	topMargin   *core.Signal[core.Points]
	animGen     uint64
	swap, yield *core.Signal[bool]
}

func newEmojiPanel(cx *core.Scope) *emojiPanel {
	return &emojiPanel{
		open:        core.NewSignal(cx, false),
		closing:     core.NewSignal(cx, false),
		expanded:    core.NewSignal(cx, false),
		searchOpen:  core.NewSignal(cx, false),
		sheetY:      core.NewAnimatedValue(cx, 0),
		composerOff: core.NewSignal[core.AnimatedNode](cx, nil),
		topMargin:   core.NewSignal[core.Points](cx, 0),
		swap:        core.NewSignal(cx, false),
		yield:       core.NewSignal(cx, false),
	}
}

func (ep *emojiPanel) composerY() core.AnimatedNode {
	if ep == nil {
		return nil
	}
	return ep.composerOff.Get()
}

func (ep *emojiPanel) composerTopMargin() core.Points {
	if ep == nil {
		return 0
	}
	return ep.topMargin.Get()
}

func (ep *emojiPanel) stopMotion(at float64) {
	ep.animGen++
	ep.sheetY.Stop()
	ep.sheetY.Set(at)
}

func (ep *emojiPanel) close() {
	ep.stopMotion(0)
	ep.closing.Set(false)
	ep.open.Set(false)
	ep.expanded.Set(false)
	ep.searchOpen.Set(false)
	ep.composerOff.Set(nil)
	ep.topMargin.Set(0)
	ep.swap.Set(false)
	ep.yield.Set(false)
}

func (ep *emojiPanel) closeAnimated(cx *core.Scope) {
	if !ep.open.GetUntracked() || ep.closing.GetUntracked() {
		return
	}
	if cx == nil || !isMobilePlatform(cx) ||
		core.Untracked(cx, cx.Env().KeyboardHeight) > 0 ||
		core.Untracked(cx, cx.Env().ReduceMotion) {
		ep.close()
		return
	}
	dur := emojiPanelKeyboardDuration(cx)
	ep.animGen++
	gen := ep.animGen
	ep.sheetY.Stop()
	cx.AnimateLayout(emojiPanelKeyboardAnimation(cx))
	ep.closing.Set(true)
	ep.expanded.Set(false)
	ep.searchOpen.Set(false)
	ep.swap.Set(false)
	ep.yield.Set(false)
	finished := false
	finish := func() {
		if finished || ep.animGen != gen {
			return
		}
		finished = true
		ep.close()
	}
	// LayoutKeyboard animates chat-composer's layout top from expandedTop to
	// bottom while sheetY eases from its current offset (delta at half height)
	// to 0 on the same curve, so the visual top moves smoothly from half height
	// to bottom without flashing at full height.
	cx.StartAnimation(core.Timing(ep.sheetY, 0, core.TimingConfig{
		Duration: dur,
		Easing:   emojiPanelKeyboardEasing,
	}), func(bool) { finish() })
	cx.AfterFunc(dur+30*time.Millisecond, finish)
}

func (ep *emojiPanel) yieldToKeyboard(cx *core.Scope) {
	if ep.open.GetUntracked() && isMobilePlatform(cx) {
		ep.expanded.Set(false)
		ep.searchOpen.Set(false)
		ep.yield.Set(true)
	}
}

func (a *App) usesEmojiPanel() bool { return a.isMobileLayout() }

func (a *App) hasOpenEmojiPanel() bool {
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel != nil && cs.emojiPanel.open.GetUntracked() && !cs.emojiPanel.closing.GetUntracked() {
			return true
		}
	}
	return false
}

func (a *App) closeEmojiPanels(cx *core.Scope) bool {
	closed := false
	for _, cs := range []*composerState{a.composer, a.threadComposer} {
		if cs != nil && cs.emojiPanel != nil && cs.emojiPanel.open.GetUntracked() && !cs.emojiPanel.closing.GetUntracked() {
			cs.emojiPanel.closeAnimated(cx)
			closed = true
		}
	}
	return closed
}

func isLandscapeWindow(win core.Size) bool {
	return win.Width > 0 && win.Height > 0 && win.Width > win.Height
}

func (a *App) storedKeyboardHeight(win core.Size) core.Points {
	if isLandscapeWindow(win) {
		return a.keyboardHeightLandscape
	}
	return a.keyboardHeightPortrait
}

func (a *App) setStoredKeyboardHeight(win core.Size, h core.Points, persist bool) {
	rounded := int(math.Round(float64(h)))
	if rounded <= 0 {
		return
	}
	landscape := isLandscapeWindow(win)
	if landscape {
		a.keyboardHeightLandscape = h
	} else {
		a.keyboardHeightPortrait = h
	}
	if !persist || a.prefsStore == nil {
		return
	}
	cur := a.prefsStore.Get()
	if landscape {
		if cur.KeyboardHeightLandscape == rounded {
			return
		}
		a.prefsStore.Save(func(p *config.Preferences) { p.KeyboardHeightLandscape = rounded })
		return
	}
	if cur.KeyboardHeightPortrait == rounded {
		return
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.KeyboardHeightPortrait = rounded })
}

// emojiPanelCollapsedHeight returns the panel height when collapsed and
// replacing the keyboard flush with the bottom of the screen (with
// SetKeyboardFloor keeping root EnvSafeArea.Bottom at 0).
func (a *App) emojiPanelCollapsedHeight(cx *core.Scope) core.Points {
	env := cx.Env()
	win := env.Window()
	kb := a.storedKeyboardHeight(win)
	if cur := env.KeyboardHeight(); cur >= uiPt(emojiPanelSearchH) && (kb == 0 || cur > kb) {
		kb = cur
	}
	var h core.Points
	if kb > 0 {
		// Match composer's keyboard position: kb + composerKeyboardGap == h + emojiPanelTopGap.
		h = kb + uiPt(composerKeyboardGap-emojiPanelTopGap)
	} else if win.Height > 0 {
		h = min(max(core.Points(float64(win.Height)*emojiPanelFallbackFraction), uiPt(emojiPanelFallbackMinH)), uiPt(emojiPanelFallbackMaxH)) + env.SafeArea().Bottom
	} else {
		h = uiPt(emojiPanelFallbackMinH) + env.SafeArea().Bottom
	}
	if win.Height > 0 {
		h = min(h, win.Height/2)
	}
	return max(h, uiPt(emojiPanelSearchH))
}

func (a *App) emojiPanelExpandedHeight(cx *core.Scope) core.Points {
	env := cx.Env()
	win := env.Window()
	collapsed := a.emojiPanelCollapsedHeight(cx)
	if win.Height <= 0 {
		return collapsed
	}
	target := core.Points(float64(win.Height) * emojiPanelExpandedFraction)
	// Bound against the chat column below the room header so the composer card
	// + emoji panel never overflow off-screen.
	colH := win.Height - env.SafeArea().Top - uiPt(52)
	if f, ok := a.chatView.columnRef.Frame(); ok && f.Size.Height > 0 {
		colH = f.Size.Height
	}
	if maxAllowed := colH - uiPt(emojiPanelMinColClearance); maxAllowed > 0 {
		target = min(target, maxAllowed)
	}
	return max(target, collapsed)
}

func (a *App) emojiPanelSearchExpandedHeight(cx *core.Scope, kb core.Points) core.Points {
	env := cx.Env()
	win := env.Window()
	colH := win.Height - env.SafeArea().Top - uiPt(52)
	if f, ok := a.chatView.columnRef.Frame(); ok && f.Size.Height > 0 {
		colH = f.Size.Height
	}
	avail := colH - kb - uiPt(emojiPanelMinColClearance)
	return max(avail, uiPt(emojiPanelSearchH))
}

// trackKeyboardHeight remembers the settled software keyboard height per
// orientation, ignoring shrinking IME close-animation frames.
func (a *App) trackKeyboardHeight(cx *core.Scope) {
	if a.prefsStore != nil {
		p := a.prefsStore.Get()
		if p.KeyboardHeightPortrait > 0 {
			a.keyboardHeightPortrait = core.Points(p.KeyboardHeightPortrait)
		}
		if p.KeyboardHeightLandscape > 0 {
			a.keyboardHeightLandscape = core.Points(p.KeyboardHeightLandscape)
		}
	}
	var (
		gen  uint64
		peak core.Points
	)
	cx.Effect(func() {
		k := cx.Env().KeyboardHeight()
		win := cx.Env().Window()
		gen++
		myGen := gen
		if k <= 0 {
			peak = 0
			return
		}
		if k < uiPt(emojiPanelSearchH) || k < peak {
			return
		}
		peak = k
		if cur := a.storedKeyboardHeight(win); cur == 0 || k > cur {
			a.setStoredKeyboardHeight(win, k, false)
		}
		cx.AfterFunc(keyboardSettleDelay, func() {
			if gen != myGen {
				return
			}
			a.setStoredKeyboardHeight(win, k, true)
		})
	})
}

func (a *App) composerEmojiPanelButton(cx *core.Scope, cs *composerState) core.Node {
	ep := cs.emojiPanel
	swaps := func() bool { return isMobilePlatform(cx) }
	keyboardIcon := func() bool { return ep.open.Get() && !ep.closing.Get() && swaps() }
	return core.View{
		LabelFunc: func() string {
			if keyboardIcon() {
				return locales.ChatShowKeyboard(cx)
			}
			return locales.ChatEmojisStickers(cx)
		},
		TestID:  "composer-emoji-button",
		Role:    core.RoleButton,
		HitSlop: rowTouchHitSlop(cx, composerButtonSize, 4),
		OnPress: func(core.PressEvent) {
			if ep.open.GetUntracked() && !ep.closing.GetUntracked() {
				if !swaps() {
					ep.close()
					return
				}
				ep.expanded.Set(false)
				ep.searchOpen.Set(false)
				ep.yield.Set(true)
				cs.focusEditor()
				return
			}
			collapsedH := core.Untracked(cx, func() core.Points { return a.emojiPanelCollapsedHeight(cx) })
			expandedH := core.Untracked(cx, func() core.Points { return a.emojiPanelExpandedHeight(cx) })
			delta := float64(max(expandedH-collapsedH, 0))
			ep.closing.Set(false)
			ep.expanded.Set(false)
			ep.searchOpen.Set(false)
			ep.yield.Set(false)
			swapping := core.Untracked(cx, cx.Env().KeyboardHeight) > 0
			ep.swap.Set(swapping)
			if !swapping && swaps() && !core.Untracked(cx, cx.Env().ReduceMotion) {
				dur := emojiPanelKeyboardDuration(cx)
				ep.stopMotion(0)
				gen := ep.animGen
				cx.AnimateLayout(emojiPanelKeyboardAnimation(cx))
				cx.StartAnimation(core.Timing(ep.sheetY, delta, core.TimingConfig{
					Duration: dur,
					Easing:   emojiPanelKeyboardEasing,
				}), func(bool) {
					if ep.animGen == gen {
						ep.sheetY.Set(delta)
					}
				})
			} else {
				ep.stopMotion(delta)
			}
			ep.open.Set(true)
			if swaps() {
				cx.DismissKeyboard()
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if ep.open.Get() && !swaps() {
				bg = p.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				FlexShrink:     core.NoShrink,
				CornerRadius:   uiPt(999),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover},
				Active:         &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: func() *core.SVG {
					if keyboardIcon() {
						return lucide.Keyboard()
					}
					return lucide.FaceSlightlySmiling()
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if ep.open.Get() && !swaps() {
						c = p.Text
					}
					return core.Style{FontSize: uiPt(16), Color: c}
				},
			},
		},
	}
}

func (a *App) composerEmojiPanel(cx *core.Scope, cs *composerState, sideInset func() core.Points) core.Node {
	ep := cs.emojiPanel
	var yieldGen uint64
	// Reserve the keyboard floor whenever this panel replaces the software
	// keyboard so root EnvSafeArea.Bottom stays 0 and LayoutKeyboard never
	// fires across keyboard <-> panel swaps.
	cx.Effect(func() {
		searchingWithKB := ep.searchOpen.Get() && cx.Env().KeyboardHeight() > 0
		if isMobilePlatform(cx) && ep.open.Get() && !ep.closing.Get() && !searchingWithKB {
			cx.SetKeyboardFloor(a.emojiPanelCollapsedHeight(cx))
		} else {
			cx.SetKeyboardFloor(0)
		}
	})
	cx.Cleanup(func() {
		cx.SetKeyboardFloor(0)
	})
	wasSearchOpen := false
	cx.Effect(func() {
		so := ep.searchOpen.Get()
		if wasSearchOpen && !so && core.Untracked(cx, cx.Env().KeyboardHeight) > 0 {
			ep.swap.Set(true)
		}
		wasSearchOpen = so
	})
	cx.Effect(func() {
		kb := cx.Env().KeyboardHeight()
		if !ep.open.Get() {
			return
		}
		collapsedH := a.emojiPanelCollapsedHeight(cx)
		targetKB := collapsedH - uiPt(composerKeyboardGap-emojiPanelTopGap)
		switch {
		case kb > 0 && ep.yield.Get():
			if kb >= targetKB {
				ep.close()
				return
			}
			yieldGen++
			myGen := yieldGen
			cx.AfterFunc(keyboardSettleDelay, func() {
				if yieldGen == myGen && ep.open.GetUntracked() && ep.yield.GetUntracked() && core.Untracked(cx, cx.Env().KeyboardHeight) > 0 {
					ep.close()
				}
			})
		case kb > 0 && !ep.swap.Get() && !ep.searchOpen.Get():
			// Composer input raised the keyboard before OnFocus arrived:
			// close immediately in the same commit so kb and panel never stack.
			ep.close()
		case kb == 0:
			yieldGen++
			ep.swap.Set(false)
		}
	})
	cx.Effect(func() {
		if !a.usesEmojiPanel() || cs.voiceNow().active() {
			cx.Untrack(ep.close)
		}
	})
	return core.Show{
		When: ep.open.Get,
		Then: func(panelCx *core.Scope) core.Node {
			collapsedH := core.Untracked(panelCx, func() core.Points { return a.emojiPanelCollapsedHeight(panelCx) })
			expandedH := core.Untracked(panelCx, func() core.Points { return a.emojiPanelExpandedHeight(panelCx) })
			delta := max(expandedH-collapsedH, 0)
			d := float64(delta)

			var panelTranslateY, bottomBarY core.AnimatedNode
			if d > 0 {
				panelTranslateY = core.Interpolate(ep.sheetY, core.Interpolation{
					Input:            []float64{0, d, float64(expandedH)},
					Output:           []float64{0, d, float64(expandedH)},
					ExtrapolateLeft:  core.ExtrapolateClamp,
					ExtrapolateRight: core.ExtrapolateExtend,
				})
				bottomBarY = core.Interpolate(ep.sheetY, core.Interpolation{
					Input:            []float64{0, d},
					Output:           []float64{0, -d},
					ExtrapolateLeft:  core.ExtrapolateClamp,
					ExtrapolateRight: core.ExtrapolateClamp,
				})
			} else {
				panelTranslateY = core.Interpolate(ep.sheetY, core.Interpolation{
					Input:            []float64{0, float64(expandedH)},
					Output:           []float64{0, float64(expandedH)},
					ExtrapolateLeft:  core.ExtrapolateClamp,
					ExtrapolateRight: core.ExtrapolateExtend,
				})
			}

			searchingWithKB := func() bool {
				return ep.searchOpen.Get() && panelCx.Env().KeyboardHeight() > 0
			}

			wasSearching := false
			panelCx.Effect(func() {
				if searchingWithKB() {
					wasSearching = true
					ep.stopMotion(0)
					ep.composerOff.Set(nil)
					ep.topMargin.Set(0)
				} else if ep.closing.Get() {
					ep.topMargin.Set(0)
				} else {
					if wasSearching {
						wasSearching = false
						if ep.expanded.GetUntracked() {
							ep.sheetY.Set(0)
						} else {
							ep.sheetY.Set(d)
						}
					}
					ep.composerOff.Set(panelTranslateY)
					ep.topMargin.Set(-delta)
				}
			})
			panelCx.Cleanup(func() {
				ep.composerOff.Set(nil)
				ep.topMargin.Set(0)
			})

			animateTo := func(target float64, onDone func()) {
				ep.animGen++
				gen := ep.animGen
				finished := false
				done := func() {
					if finished || ep.animGen != gen {
						return
					}
					finished = true
					if onDone != nil {
						onDone()
					}
				}
				if core.Untracked(panelCx, panelCx.Env().ReduceMotion) {
					ep.sheetY.Set(target)
					done()
					return
				}
				panelCx.Run(func() {
					panelCx.StartAnimation(core.Timing(ep.sheetY, target, core.TimingConfig{
						Duration: emojiPanelMotionTime,
						Easing:   core.BezierEasing(core.EaseOut),
					}), func(bool) { done() })
					panelCx.AfterFunc(emojiPanelMotionTime+30*time.Millisecond, done)
				})
			}

			finishDrag := func(curY, vy float64, cancelled bool) {
				wasExpanded := ep.expanded.GetUntracked()
				rest := d
				if wasExpanded {
					rest = 0
				}
				if cancelled {
					animateTo(rest, nil)
					return
				}
				thresh := float64(uiPt(emojiPanelDragThreshold))
				if !wasExpanded {
					if d > 0 && (curY <= d-thresh || vy <= -emojiPanelFlickVelocity) {
						ep.expanded.Set(true)
						animateTo(0, nil)
						return
					}
					if curY >= d+thresh || vy >= emojiPanelFlickVelocity {
						animateTo(float64(expandedH), ep.close)
						return
					}
					animateTo(d, nil)
					return
				}
				if curY >= d+thresh || (curY > d && vy >= emojiPanelFlickVelocity) {
					ep.expanded.Set(false)
					animateTo(float64(expandedH), ep.close)
					return
				}
				if curY >= thresh || vy >= emojiPanelFlickVelocity {
					ep.expanded.Set(false)
					animateTo(d, nil)
					return
				}
				animateTo(0, nil)
			}

			handlePan := func(e core.PanEvent) {
				if core.Untracked(panelCx, panelCx.Env().KeyboardHeight) > 0 {
					return
				}
				switch e.Phase {
				case core.GestureBegan:
					ep.animGen++
					ep.sheetY.Stop()
				case core.GestureEnded, core.GestureCancelled:
					finishDrag(float64(e.Values.Y), float64(e.Velocity.Y), e.Phase == core.GestureCancelled)
				}
			}

			panAct := core.PanActivation{ActiveOffsetY: 8, FailOffsetX: 12}

			grabber := core.Show{
				When: func() bool { return panelCx.Env().KeyboardHeight() == 0 },
				Then: func(grabCx *core.Scope) core.Node {
					return core.View{
						TestID:        "composer-emoji-panel-grabber",
						Role:          core.RoleButton,
						LabelFunc:     func() string { return baselocales.SheetGrabber(grabCx) },
						NoFocus:       true,
						HitSlop:       core.Edges{Top: uiPt(6), Bottom: uiPt(6)},
						PanActivation: panAct,
						PanValues:     core.AnimatedXY{Y: ep.sheetY},
						OnPan:         handlePan,
						OnPress: func(core.PressEvent) {
							if core.Untracked(panelCx, panelCx.Env().KeyboardHeight) > 0 {
								return
							}
							if ep.expanded.GetUntracked() {
								ep.expanded.Set(false)
								animateTo(d, nil)
							} else if d > 0 {
								ep.expanded.Set(true)
								animateTo(0, nil)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Height:         core.Pt(uiPt(emojiPanelGrabberHitH)),
								FlexShrink:     core.NoShrink,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
							}
						},
						Children: []core.Node{
							core.View{
								PointerEvents: core.PointerEventsNone,
								StyleFunc: func() core.Style {
									return core.Style{
										Width:        core.Pt(uiPt(emojiPanelGrabberW)),
										Height:       core.Pt(uiPt(emojiPanelGrabberH)),
										CornerRadius: uiPt(999),
										Background:   a.roles().FillStronger,
									}
								},
							},
						},
					}
				},
			}

			body := core.View{
				TestID:                 "composer-emoji-panel-body",
				PanActivation:          panAct,
				PanScrollHandoff:       true,
				PanScrollHandoffUpFunc: func() bool { return !ep.expanded.Get() && !ep.searchOpen.Get() && panelCx.Env().KeyboardHeight() == 0 },
				PanValues:              core.AnimatedXY{Y: ep.sheetY},
				OnPan:                  handlePan,
				Style: core.Style{
					Direction: core.Column,
					FlexGrow:  1,
					FlexBasis: core.Pt(0),
					MinHeight: core.Pt(0),
				},
				Children: []core.Node{
					core.Dynamic(func(dynCx *core.Scope) core.Node {
						a.selectedRoom.Get()
						return core.Untracked(dynCx, func() core.Node {
							opts := a.composerPickerOptions(dynCx, cs, nil, true)
							opts.OnDemandSearch = true
							opts.SearchOpen = ep.searchOpen
							opts.BottomBarY = func() core.AnimatedNode {
								if searchingWithKB() {
									return nil
								}
								return bottomBarY
							}
							opts.BottomBarSkirtHeight = delta
							opts.BottomBarSafeInset = func() core.Points {
								if !isMobilePlatform(panelCx) || searchingWithKB() {
									return 0
								}
								return panelCx.Env().SafeArea().Bottom
							}
							return a.emojiPickerPanel(dynCx, opts)
						})
					}),
				},
			}

			return core.View{
				TestID: "composer-emoji-panel",
				StyleFunc: func() core.Style {
					p := a.roles()
					h := expandedH
					if kb := panelCx.Env().KeyboardHeight(); kb > 0 && ep.searchOpen.Get() {
						if ep.expanded.Get() {
							h = a.emojiPanelSearchExpandedHeight(panelCx, kb)
						} else {
							h = uiPt(emojiPanelSearchH)
						}
					}
					inset := sideInset()
					st := core.Style{
						Direction:  core.Column,
						FlexShrink: core.NoShrink,
						Height:     core.Pt(h),
						Margin:     core.Edges{Left: -inset, Top: uiPt(emojiPanelTopGap), Right: -inset},
						Background: p.View,
						Overflow:   core.Hidden,
					}
					if ep.closing.Get() {
						st.Position = core.Absolute
						st.Left = core.Pt(0)
						st.Right = core.Pt(0)
						st.Top = core.Pct(100)
						st.Margin = core.Edges{}
						st.PointerEvents = core.PointerEventsNone
					}
					return st
				},
				Children: []core.Node{
					grabber,
					body,
				},
			}
		},
	}
}
