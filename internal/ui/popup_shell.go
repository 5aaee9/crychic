// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/locales"
	"crychic/internal/theme"
)

type adwPopupSpec struct {
	Open         func() bool
	OnOpenChange func(open bool, reason base.Reason)
	// CanPop yields platform Back to the enclosed nsgo stack.
	CanPop func() bool
	// LocalBack leaves a temporary mode without moving the dialog.
	LocalBack  func() func()
	Title      string
	TitleFunc  func() string
	Label      string
	LabelFunc  func() string
	Width      core.Points
	Height     core.Points
	MaxHeight  core.Points
	SizeFunc   func(win core.Size) (core.Points, core.Points)
	FullScreen func() bool
	// MobileFullScreen lets the dialog cover the whole window in mobile
	// layout mode (when the window is narrow enough that the room header
	// fits at most one tool). It keeps the dialog's header and footer and
	// clears the safe area and software keyboard; wider windows keep the
	// centered card.
	MobileFullScreen bool
	Immersive        bool
	// NativeHeader lets an immersive subpage own Back and Close while it is on top.
	NativeHeader func() bool
	// CustomMobileBack suppresses adwPopup's floating mobile back button on
	// Immersive dialogs that render their own inline back button (such as
	// global search and settings).
	CustomMobileBack bool
	SearchBack       *core.Signal[popupCardBack]
	HeaderExtra      []core.Node
	Overlay          []core.Node
	Body             []core.Node
	Footer           []core.Node
	FooterVisible    func() bool
	Zoom             func() *popupZoom
	// Layer lies over the dialog in the layer that holds it, as a picture
	// growing into it does.
	Layer []core.Node
	// OnClosed runs once the dialog has finished closing.
	OnClosed func()
}

// A shared picture transition owns both the opacity and the exit lifetime.
type popupZoom struct {
	progress       *core.AnimatedValue
	closing        *core.Signal[bool]
	onBackProgress func(core.BackProgress)
}

// Keep the dialog mounted through its exit. Only the open predicate is watched
// while closed; the next mount samples the layout and owns its gesture state.
func (a *App) adwPopup(cx *core.Scope, spec adwPopupSpec) core.Node {
	if spec.Open == nil {
		return nil
	}
	mounted := core.NewSignal(cx, core.Untracked(cx, spec.Open))
	wasOpen := false
	lastInstant := a.popupInstantCloseGen
	finish := func() {
		if !mounted.GetUntracked() || core.Untracked(cx, spec.Open) {
			return
		}
		mounted.Set(false)
		if spec.OnClosed != nil {
			cx.Untrack(spec.OnClosed)
		}
	}
	cx.Effect(func() {
		open := spec.Open()
		// Dismiss before an AutoFocus input takes focus on mount.
		if open != wasOpen && core.Untracked(cx, cx.Env().KeyboardHeight) > 0 {
			cx.DismissKeyboard()
		}
		wasOpen = open
		if open {
			lastInstant = a.popupInstantCloseGen
			mounted.Set(true)
		} else if spec.MobileFullScreen && lastInstant != a.popupInstantCloseGen {
			finish()
		}
	})
	return core.Show{
		When: mounted.Get,
		Then: func(cx *core.Scope) core.Node {
			popup := popupShell{app: a, cx: cx, spec: spec}
			if spec.MobileFullScreen && spec.Zoom != nil {
				// A second thumbnail can replace the first during shrink-out.
				return core.Dynamic(func(*core.Scope) core.Node {
					return popup.dialog(finish, spec.Zoom())
				})
			}
			return popup.dialog(finish, nil)
		},
	}
}

type popupShell struct {
	app  *App
	cx   *core.Scope
	spec adwPopupSpec
}

func (p *popupShell) mobile() bool {
	return p.spec.MobileFullScreen && p.app.isMobileLayout()
}

func (p *popupShell) arrow() bool {
	return p.mobile() && !p.app.verticalBar.holdsBack()
}

func (p *popupShell) nativeHeader() bool {
	return p.spec.NativeHeader != nil && p.spec.NativeHeader()
}

func (p *popupShell) close() {
	if p.spec.OnOpenChange != nil {
		p.spec.OnOpenChange(false, 0)
	}
}

func (p *popupShell) localBack() func() {
	if p.cx.Env().KeyboardHeight() > 0 {
		return p.cx.DismissKeyboard
	}
	if p.spec.LocalBack != nil {
		return p.spec.LocalBack()
	}
	return nil
}

func (p *popupShell) back() {
	if run := p.localBack(); run != nil {
		run()
	} else if p.spec.OnOpenChange != nil {
		p.spec.OnOpenChange(false, base.ReasonCancel)
	}
}

func (p *popupShell) canDismiss() bool {
	return p.spec.CanPop == nil || !p.spec.CanPop()
}

func (p *popupShell) dialog(finish func(), zoom *popupZoom) core.Node {
	spec := p.spec
	label := spec.Label
	labelFunc := spec.LabelFunc
	if labelFunc == nil && label == "" {
		if spec.TitleFunc != nil {
			labelFunc = spec.TitleFunc
		} else {
			label = spec.Title
		}
	}
	dialog := base.Dialog{
		Open:            spec.Open,
		OnOpenChange:    spec.OnOpenChange,
		OnClose:         finish,
		OnCancel:        p.back,
		NoCloseOnEscape: true,
		Animation:       core.ModalNone,
		Label:           label,
		LabelFunc:       labelFunc,
		BackdropStyle: core.Style{
			Background: core.RGBA(0x000000, 0.28),
			Transition: core.Transition{
				Duration:   170 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionOpacity,
			},
		},
		BackdropStartingStyle: core.Style{Opacity: core.Alpha(0)},
		BackdropEndingStyle:   core.Style{Opacity: core.Alpha(0)},
		After:                 spec.Layer,
		LayerStyle:            core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		PopupStyle:            core.Style{Overflow: core.Hidden},
	}
	if spec.FullScreen == nil && !spec.MobileFullScreen {
		dialog.LayerStyle.Padding = core.Edges{Left: uiPt(24), Right: uiPt(24)}
	}

	// Freeze the motion, not the geometry: rotation must keep the input and focus.
	mobile := core.Untracked(p.cx, p.mobile)
	switch {
	case zoom != nil:
		p.popupZoomShell(&dialog, zoom)
		dialog.Android.StatusBarTranslucent = mobile
	case mobile:
		p.popupMobileShell(&dialog)
	default:
		p.popupDesktopShell(&dialog)
	}
	return dialog
}

func (p *popupShell) content(cx *core.Scope, ref *core.Ref) core.Node {
	trackActiveModal(cx, p.spec.Open)
	// Register after the dismissal gesture so a local action wins without a preview.
	cx.OnBackPressWith(func() bool {
		p.back()
		return true
	}, core.BackOptions{Takes: func() bool { return p.localBack() != nil }})
	view := core.View{
		Ref:         ref,
		OnMouseDown: func(e core.MouseButtonEvent) { p.app.backMouseButton(cx, e) },
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			MinHeight:  core.Pt(0),
			Direction:  core.Column,
		},
		Children: p.popupChrome(),
	}
	if p.spec.MobileFullScreen {
		view.StyleFunc = func() core.Style {
			if !p.mobile() {
				return core.Style{}
			}
			bottom := core.EnvSafeArea
			if cx.Env().KeyboardHeight() > 0 {
				bottom = core.EnvKeyboard
			}
			return core.Style{
				Background: theme.ColorView,
				PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Right: core.EnvSafeArea, Bottom: bottom, Left: core.EnvSafeArea},
			}
		}
	}
	return view
}

const popupContentInset core.Points = 16

func (p *popupShell) popupChrome() []core.Node {
	spec := p.spec
	body := p.app.catchBoundary("dialog body", nil, func(*core.Scope) core.Node {
		return core.Group(spec.Body)
	})
	children := make([]core.Node, 0, 4)
	if spec.Immersive {
		children = append(children, p.immersiveStage(body))
	} else {
		children = append(children, p.headerBar())
		if spec.Height <= 0 && spec.SizeFunc == nil && !spec.MobileFullScreen {
			// Content-sized cards scroll the body to keep the footer in reach.
			body = core.Scroll{
				Style:    core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
				Behavior: core.ScrollBehavior{NoBounces: true, KeyboardShouldPersistTaps: core.KeyboardTapsHandled},
				Children: []core.Node{body},
			}
		}
		children = append(children, body)
	}
	if len(spec.Footer) > 0 {
		footerBar := core.View{
			Style: core.Style{
				FlexShrink:     core.NoShrink,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyEnd,
				Gap:            uiPt(adwControlGap),
				Padding:        core.Edges{Left: uiPt(popupContentInset), Top: uiPt(10), Right: uiPt(popupContentInset), Bottom: uiPt(12)},
				Borders:        core.Edges{Top: 1},
				BorderColor:    theme.ColorHairline,
			},
			Children: spec.Footer,
		}
		if spec.FooterVisible != nil {
			children = append(children, core.Show{
				When: spec.FooterVisible,
				Then: func(*core.Scope) core.Node { return footerBar },
			})
		} else {
			children = append(children, footerBar)
		}
	}
	if spec.MobileFullScreen {
		children = append(children, p.verticalBarBack())
	}
	return children
}

func (p *popupShell) immersiveStage(body core.Node) core.Node {
	spec := p.spec
	stageChildren := make([]core.Node, 0, len(spec.Overlay)+3)
	stageChildren = append(stageChildren, body)
	stageChildren = append(stageChildren, spec.Overlay...)
	stageChildren = append(stageChildren, core.Show{
		When: func() bool { return !p.mobile() && !p.nativeHeader() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position: core.Absolute,
					Top:      core.Pt(uiPt(headerBackInset)),
					Right:    core.Pt(uiPt(headerBackInset)),
				},
				Children: []core.Node{p.app.adwCloseButton(cx, p.close)},
			}
		},
	})
	if spec.MobileFullScreen && !spec.CustomMobileBack {
		stageChildren = append(stageChildren, core.Show{
			When: func() bool { return p.arrow() && !p.nativeHeader() },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Position: core.Absolute,
						Top:      core.Pt(uiPt(headerBackInset)),
						Left:     core.Pt(uiPt(headerBackInset)),
					},
					Children: []core.Node{p.app.adwFloatingBackButton(cx, p.back)},
				}
			},
		})
	}
	return core.View{
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			FlexBasis:  core.Pt(0),
			MinHeight:  core.Pt(0),
			Position:   core.Relative,
			Direction:  core.Column,
		},
		Children: stageChildren,
	}
}

func (p *popupShell) headerBar() core.Node {
	spec := p.spec
	headerRight := make([]core.Node, 0, len(spec.HeaderExtra)+1)
	headerRight = append(headerRight, spec.HeaderExtra...)
	headerRight = append(headerRight, core.Show{
		When: func() bool { return !p.mobile() },
		Then: func(cx *core.Scope) core.Node { return p.app.adwCloseButton(cx, p.close) },
	})

	title := paneTitle(p.cx, spec.TitleFunc)
	title.Content = spec.Title
	headerBar := core.View{
		Style: core.Style{
			Height:         core.Pt(uiPt(headerBarHeight)),
			FlexShrink:     core.NoShrink,
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Left: uiPt(popupContentInset), Right: uiPt(headerBackInset)},
			Gap:            uiPt(adwControlGap),
			Borders:        core.Edges{Bottom: 1},
			BorderColor:    theme.ColorHairline,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(adwInlineGap)},
				Children: []core.Node{
					core.Show{
						When: p.arrow,
						Then: func(cx *core.Scope) core.Node {
							return p.app.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, p.back)
						},
					},
					title,
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(adwInlineGap), FlexShrink: core.NoShrink},
				Children: headerRight,
			},
		},
	}
	if spec.MobileFullScreen {
		headerBar.StyleFunc = func() core.Style {
			if !p.mobile() {
				return core.Style{}
			}
			pad := core.Edges{Left: uiPt(popupContentInset), Right: uiPt(12)}
			if !p.app.verticalBar.holdsBack() {
				pad.Left = uiPt(headerBackInset)
			}
			return core.Style{Padding: pad}
		}
	}
	if spec.FullScreen == nil {
		return headerBar
	}
	return core.Show{
		When: func() bool { return !spec.FullScreen() },
		Then: func(*core.Scope) core.Node { return headerBar },
	}
}

func (p *popupShell) verticalBarBack() core.Node {
	// The page carries the button with it as it slides in and out.
	return core.Show{
		When: func() bool {
			return p.mobile() && p.app.verticalBar.holdsBack() && !p.nativeHeader() && (p.spec.FullScreen == nil || !p.spec.FullScreen())
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					at := p.app.verticalBar.back.Get()
					return core.Style{Position: core.Absolute, Left: core.Pt(at.X), Top: core.Pt(at.Y)}
				},
				Children: []core.Node{p.app.barBackButton(cx, func() string { return locales.CommonBack(cx) }, p.back)},
			}
		},
	}
}

func (p *popupShell) transition(duration time.Duration) core.Transition {
	props := core.TransitionOpacity | core.TransitionTransform
	if p.spec.FullScreen != nil {
		props |= core.TransitionBorder | core.TransitionShadow | core.TransitionBackground
	}
	return core.Transition{Duration: duration, Easing: snappyCurve, Properties: props}
}

// The thumbnail carries the movement. The dialog and its contents only fade.
func (p *popupShell) popupZoomShell(dialog *base.Dialog, zoom *popupZoom) {
	// Route backdrop presses through cancel so Dialog doesn't unmount its
	// layer until the shared animation reaches the thumbnail.
	dialog.NoCloseOnBackdropPress = true
	dialog.Open = func() bool { return p.spec.Open() || zoom.closing.Get() }
	fade := &core.AnimatedStyle{Opacity: zoom.progress}
	dialog.TestID = "zoom-panel"
	dialog.BackdropTestID = "zoom-backdrop"
	dialog.BackdropStyle.Transition = core.Transition{}
	dialog.BackdropStyle.Animated = fade
	dialog.PopupStyle.Animated = fade
	transition := p.transition(motionPane)
	transition.Properties &^= core.TransitionOpacity
	dialog.PopupStyleFunc = func() core.Style { return p.frameStyle(transition, nil) }
	dialog.Children = []core.Node{core.Func(func(cx *core.Scope) core.Node {
		cx.OnBackPressWith(func() bool {
			p.close()
			return true
		}, core.BackOptions{
			Takes:      p.canDismiss,
			OnProgress: zoom.onBackProgress,
		})
		return p.content(cx, nil)
	})}
}

func (p *popupShell) popupMobileShell(dialog *base.Dialog) {
	if back := p.spec.SearchBack; back != nil {
		p.searchShell(dialog, back)
		return
	}
	dialog.StartingStyle = core.Style{Transform: core.Transform{TranslateX: p.slideWidth()}}
	dialog.EndingStyle = dialog.StartingStyle
	transition := p.transition(navSlideDuration)
	dialog.PopupStyle.Transition = transition
	dialog.PopupStyleFunc = func() core.Style { return p.frameStyle(transition, nil) }

	// Predictive back fades this scrim along with the moving page.
	scrim := new(core.Ref)
	dialog.BackdropRef = scrim
	dialog.BackdropTestID = "popup-scrim"
	dialog.BackdropStyle.Background = core.RGBA(0x000000, navScrimAlpha)
	dialog.BackdropStyle.Transition = navSlideTransition()
	dialog.Android.StatusBarTranslucent = true
	finish := dialog.OnClose
	dialog.Children = []core.Node{core.Func(func(cx *core.Scope) core.Node {
		page := new(core.Ref)
		cx.OnBackPressWith(func() bool {
			p.close()
			return true
		}, core.BackOptions{
			Takes: func() bool { return p.mobile() && p.canDismiss() },
			Preview: func() (moving, uncovered, scrimRef *core.Ref) {
				if cx.Env().ReduceMotion() {
					return nil, nil, nil
				}
				return page, &p.app.rootViewRef, scrim
			},
			Previewed: func() {
				// Retire the page in the gesture's commit to avoid a one-frame flash.
				cx.Batch(func() {
					p.app.closeMobilePopupInstant(p.close)
					finish()
				})
			},
		})
		return p.content(cx, page)
	})}
}

func (p *popupShell) slideWidth() core.Points {
	if p.app.rawWidth != nil {
		if width := p.app.rawWidth.GetUntracked(); width > 0 {
			return core.Points(width)
		}
	}
	if width := core.Untracked(p.cx, p.cx.Env().Window).Width; width > 0 {
		return width
	}
	return uiPt(480)
}

type popupCardBack struct {
	dragging bool
	progress float32
}

func (p *popupShell) searchShell(dialog *base.Dialog, back *core.Signal[popupCardBack]) {
	dialog.Android.StatusBarTranslucent = true
	dialog.TestID = "search-panel"
	dialog.StartingStyle = core.Style{Opacity: core.Alpha(0), Transform: core.Transform{TranslateY: -uiPt(12)}}
	dialog.EndingStyle = dialog.StartingStyle
	transition := p.transition(motionQuick)
	dialog.BackdropStyle.Transition = core.Transition{}
	fade := func() core.Style {
		gesture := back.Get()
		style := core.Style{Opacity: core.Alpha(1 - gesture.progress)}
		if !gesture.dragging {
			style.Transition = transition
		}
		return style
	}
	dialog.BackdropStyleFunc = fade
	dialog.PopupStyleFunc = func() core.Style {
		style := p.frameStyle(core.Transition{}, nil)
		motion := fade()
		style.Opacity, style.Transition = motion.Opacity, motion.Transition
		return style
	}
	dialog.Children = p.cardContent(back)
}

func (p *popupShell) popupDesktopShell(dialog *base.Dialog) {
	dialog.StartingStyle = core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.92, TranslateY: uiPt(14)},
	}
	dialog.EndingStyle = core.Style{
		Opacity:   core.Alpha(0),
		Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(6)},
	}
	if isMobilePlatform(p.cx) {
		// Continue down past the predictive preview's 24pt, 0.95-scale pose.
		dialog.EndingStyle.Transform = core.Transform{Scale: 0.90, TranslateY: uiPt(48)}
	}
	transition := p.transition(motionNormal)
	back := core.NewSignal(p.cx, popupCardBack{})
	dialog.PopupStyleFunc = func() core.Style { return p.frameStyle(transition, back) }
	dialog.Children = p.cardContent(back)
}

func (p *popupShell) cardContent(back *core.Signal[popupCardBack]) []core.Node {
	return []core.Node{core.Func(func(cx *core.Scope) core.Node {
		cx.Cleanup(func() { back.Set(popupCardBack{}) })
		cx.OnBackPressWith(func() bool {
			p.close()
			if core.Untracked(cx, p.spec.Open) {
				back.Set(popupCardBack{})
			}
			return true
		}, core.BackOptions{
			Takes: p.canDismiss,
			OnProgress: func(event core.BackProgress) {
				if cx.Env().ReduceMotion() {
					back.Set(popupCardBack{})
					return
				}
				switch event.Phase {
				case core.BackGestureStart, core.BackGestureMove:
					back.Set(popupCardBack{dragging: true, progress: event.Progress})
				case core.BackGestureCancel:
					back.Set(popupCardBack{})
				case core.BackGestureFinish:
					back.Set(popupCardBack{progress: back.GetUntracked().progress})
				}
			},
		})
		return p.content(cx, nil)
	})}
}

func (p *popupShell) frameStyle(transition core.Transition, back *core.Signal[popupCardBack]) core.Style {
	fullScreen := p.spec.FullScreen != nil && p.spec.FullScreen()
	if fullScreen || p.mobile() {
		background := theme.ColorRail
		if !fullScreen {
			background = core.Transparent
		}
		return core.Style{
			Width:       core.Pct(100),
			Height:      core.Pct(100),
			FlexShrink:  core.NoShrink,
			Direction:   core.Column,
			BorderCurve: core.BorderCurveContinuous,
			Background:  background,
			BorderColor: core.Transparent,
			Color:       theme.ColorText,
			Shadows:     []core.BoxShadow{{Color: core.Transparent}},
			Transition:  transition,
		}
	}

	style := p.cardStyle()
	var gesture popupCardBack
	if back != nil {
		gesture = back.Get()
	}
	if !gesture.dragging {
		style.Transition = transition
	}
	if gesture.progress > 0 {
		eased := float32(math.Sqrt(float64(gesture.progress)))
		style.Transform = core.Transform{Scale: 1 - 0.05*eased, TranslateY: uiPt(24) * core.Points(eased)}
		style.Opacity = core.Alpha(1 - 0.15*eased)
	}
	return style
}

func (p *popupShell) cardStyle() core.Style {
	cx, spec := p.cx, p.spec
	win := cx.Env().Window()
	barWidth := p.app.verticalBar.taken()
	win.Width -= barWidth
	windowMargin := uiPt(24)
	maxW := max(uiPt(240), win.Width-2*windowMargin)
	maxH := max(uiPt(200), win.Height-2*windowMargin)
	// A software keyboard leaves the card the space between it and
	// the status bar.
	margin := core.EnvEdges{Bottom: core.EnvKeyboard}
	if keyboard := cx.Env().KeyboardHeight(); keyboard > 0 {
		margin.Top = core.EnvSafeArea
		maxH = max(uiPt(120), win.Height-core.Insets(cx).Top-keyboard-uiPt(16))
	}
	if spec.MaxHeight > 0 && spec.MaxHeight < maxH {
		maxH = spec.MaxHeight
	}
	w, h := spec.Width, spec.Height
	if spec.SizeFunc != nil {
		w, h = spec.SizeFunc(win)
	}
	st := core.Style{
		Width:        core.Pt(w),
		MaxWidth:     core.Pt(maxW),
		MaxHeight:    core.Pt(maxH),
		MarginEnv:    margin,
		FlexShrink:   core.NoShrink,
		Direction:    core.Column,
		CornerRadius: uiPt(16),
		BorderCurve:  core.BorderCurveContinuous,
		BorderWidth:  1,
		Background:   theme.ColorSidebar,
		BorderColor:  theme.ColorBorder,
		Color:        theme.ColorText,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(12)}, Blur: uiPt(32), Color: theme.ColorShadow}},
	}
	if h > 0 {
		st.Height = core.Pt(h)
	}
	// Center the card in what the vertical bar leaves.
	if barWidth > 0 {
		st.MarginEnv.Left, st.MarginEnv.Right = core.EnvSafeArea, core.EnvSafeArea
	}
	return st
}
