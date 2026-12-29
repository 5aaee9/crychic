// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"crychic/internal/matrix/media"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxlink"
	"crychic/internal/mediacodec"
	"crychic/internal/mxhtml"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// lightboxTarget holds the image currently open in the full-size preview dialog.
type lightboxTarget struct {
	EventID          id.EventID
	RoomID           id.RoomID
	UploadID         int    // > 0 when previewing a pending composer image upload
	LocalPath        string // local file path when previewing a pending upload
	Data             []byte // in-memory image bytes (e.g. image pack import preview)
	DataKey          string // cache key for Data
	ReadOnly         bool   // hide edit and message-sender chrome
	Gallery          []*lightboxTarget
	GalleryIndex     int
	MXC              id.ContentURIString
	EncFile          *event.EncryptedFileInfo
	Caption          string
	FormattedCaption string
	Filename         string
	MIME             string
	IsSticker        bool
	IsVideo          bool
	// Thumb names the picture the timeline shows for the message, which
	// stands in while the viewer loads its own.
	Thumb           media.Ref
	Size            int64
	Width           int
	Height          int
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	SenderColorIdx  int
	Timestamp       time.Time
}

func lightboxTargetFromMessage(m *state.Message) *lightboxTarget {
	if m == nil {
		return nil
	}
	return &lightboxTarget{
		EventID:          m.EventID,
		RoomID:           m.RoomID,
		MXC:              m.MediaMXC,
		EncFile:          m.MediaFile,
		Caption:          m.Body,
		FormattedCaption: m.FormattedBody,
		Filename:         m.MediaFilename,
		MIME:             m.MediaMime,
		IsSticker:        m.IsSticker,
		IsVideo:          isVideoMessage(m),
		Thumb:            media.MessageMediaRef(m, inlineImageMaxEdge),
		Size:             m.MediaSize,
		Width:            m.MediaWidth,
		Height:           m.MediaHeight,
		Sender:           m.Sender,
		SenderName:       m.SenderName,
		SenderAbbr:       m.SenderAbbr,
		SenderAvatarMXC:  m.SenderAvatarMXC,
		SenderColorIdx:   m.SenderColorIdx,
		Timestamp:        m.Timestamp,
	}
}

func coreAppearance(mode config.AppearanceMode) core.Appearance {
	switch mode {
	case config.AppearanceLight:
		return core.AppearanceLight
	case config.AppearanceDark:
		return core.AppearanceDark
	default:
		return core.AppearanceSystem
	}
}

func (a *App) initThemeSignals(cx *core.Scope) {
	a.schemes = core.NewSignalFunc(cx, a.loadSchemes(), nil)
	a.shownRoles = core.NewMemo(cx, func() theme.Roles { return theme.Derive(a.variant(a.isDark()), a.look()) })
	cx.Effect(func() { cx.SetTheme(BuildThemeFor(a.variant(false), a.variant(true), a.look())) })
}

// look is what besides the scheme decides the app's colors: the user's
// contrast and accent, and the system's request for more contrast.
func (a *App) look() theme.Look {
	var l theme.Look
	if a.contrast != nil {
		l.Contrast, l.Accent = a.contrast.Get(), a.accentColor.Get()
	}
	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()
	if rcx != nil {
		l.HighContrast = rcx.Env().IncreaseContrast()
		if l.Accent == config.AccentSystem {
			l.SystemAccent = rcx.Env().AccentColor()
		}
	}
	return l
}

// activeSchemes returns the loaded color schemes with Android's live Material
// You dynamic scheme prepended when running on Android 12+.
func (a *App) activeSchemes() theme.Registry {
	reg := theme.Builtin
	if a.schemes != nil {
		reg = a.schemes.Get()
	}
	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()
	if rcx != nil && rcx.Env().OS() == core.OSAndroid {
		if dc, ok := rcx.Env().DynamicColors(); ok {
			return reg.WithDynamic(dc)
		}
	}
	return reg
}

// variant is the color scheme variant chosen for the given appearance.
func (a *App) variant(dark bool) theme.Variant {
	reg := a.activeSchemes()
	switch {
	case a.schemes == nil:
		return reg.Lookup("", dark)
	case dark:
		return reg.Lookup(a.darkScheme.Get(), true)
	default:
		return reg.Lookup(a.lightScheme.Get(), false)
	}
}

func (a *App) isDark() bool {
	if a.appearance != nil {
		switch a.appearance.Get() {
		case config.AppearanceLight:
			return false
		case config.AppearanceDark:
			return true
		}
	}
	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()
	if rcx != nil {
		return rcx.Dark()
	}
	return true
}

func (a *App) roles() theme.Roles {
	if a.shownRoles != nil {
		return a.shownRoles.Get()
	}
	return RolesFor(a.variant(a.isDark()), a.look())
}

// languageDisplayName names lang in itself, or "Follow system" in the active language for "".
func (a *App) languageDisplayName(cx *core.Scope, lang string) string {
	if lang == "" {
		return locales.LanguageSystem(cx)
	}
	return locales.In(lang).LanguageName()
}

func (a *App) tooltip(text string) core.Node {
	if text == "" {
		return nil
	}
	return a.tooltipBubble(text, nil)
}

func (a *App) tooltipFunc(text func() string) core.Node {
	if text == nil {
		return nil
	}
	return a.tooltipBubble("", text)
}

func (a *App) tooltipBubble(text string, textFunc func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Background:   p.Popover,
				BorderWidth:  1,
				BorderColor:  p.Border,
				CornerRadius: uiPt(6),
				BorderCurve:  core.BorderCurveContinuous,
				Padding:      core.Symmetric(uiPt(4), uiPt(8)),
				MaxWidth:     core.Pt(uiPt(280)),
				FontFamily:   a.effectiveUIFontFamilyOverride(),
				Shadows: []core.BoxShadow{
					{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: p.Shadow},
				},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:     text,
				ContentFunc: textFunc,
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Color:      p.Text,
						FontSize:   uiPt(12),
						FontWeight: core.FontWeightMedium,
					}
				},
			},
		},
	}
}

func (a *App) sectionHeader(cx *core.Scope, title func() string, collapsed func() bool, setCollapsed func(bool)) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) {
			setCollapsed(!collapsed())
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Left: uiPt(10), Top: uiPt(12), Right: uiPt(8), Bottom: uiPt(5)},
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(12),
						FontWeight: core.FontWeightBold,
						Color:      a.roles().TextSubtle,
					}
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				ic := lucide.ChevronDown()
				if collapsed() {
					ic = lucide.ChevronRight()
				}
				return core.Icon{
					SVG: ic,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), Color: a.roles().TextSubtle}
					},
				}
			}),
		},
	}
}

func formatSidebarTimestamp(msgs locales.Messages, t time.Time) string {
	return formatSidebarTimestampAt(msgs, t, time.Now())
}

func formatSidebarTimestampAt(msgs locales.Messages, t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	nowLocal := now.Local()
	y1, m1, d1 := local.Date()
	y2, m2, d2 := nowLocal.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return msgs.TimeShort(local)
	}
	yesterday := nowLocal.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if y1 == yy && m1 == ym && d1 == yd {
		return msgs.DateYesterday()
	}
	if nowLocal.Sub(local) > 0 && nowLocal.Sub(local) < 6*24*time.Hour {
		return msgs.DateWeekdayShort(local)
	}
	if y1 == y2 {
		return msgs.DateMonthDay(local)
	}
	return msgs.DateYearMonthDay(local)
}

func (a *App) adwIconButtonFunc(cx *core.Scope, svg func() *core.SVG, tip func() string, active func() bool, onPress func()) core.View {
	var press func(core.PressEvent)
	if onPress != nil {
		press = func(core.PressEvent) { onPress() }
	}
	return core.View{
		LabelFunc: tip,
		Tooltip:   a.tooltipFunc(tip),
		HitSlop:   rowTouchHitSlop(cx, 32, 4),
		OnPress:   press,
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if active != nil && active() {
				bg = p.Active
			}
			return core.Style{
				Width:          core.Pt(uiPt(32)),
				Height:         core.Pt(uiPt(32)),
				CornerRadius:   uiPt(7),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Hover},
				Disabled:       &core.Style{Opacity: core.Alpha(0.5), Cursor: core.CursorDefault},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVGFunc: svg,
				StyleFunc: func() core.Style {
					p := a.roles()
					c := p.TextSecondary
					if active != nil && active() {
						c = p.Text
					}
					return core.Style{FontSize: uiPt(16), Color: c}
				},
			},
		},
	}
}

type adwPopupSpec struct {
	Open         func() bool
	OnOpenChange func(open bool, reason base.Reason)
	// OnBack handles Escape and the platform back button before the dialog
	// closes, returning true to keep it open.
	OnBack     func() bool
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
	// CustomMobileBack suppresses adwPopup's floating mobile back button on
	// Immersive dialogs that render their own inline back button (such as
	// global search and settings).
	CustomMobileBack bool
	HeaderExtra      []core.Node
	Overlay          []core.Node
	Body             []core.Node
	Footer           []core.Node
	FooterVisible    func() bool
	// Zoom reports, while the dialog is closed, that it opens out of a
	// picture that grows into it: the dialog then only fades in and out,
	// so the picture carries the motion. Only MobileFullScreen dialogs
	// read it.
	Zoom func() bool
	// Layer lies over the dialog in the layer that holds it, as a picture
	// growing into it does.
	Layer []core.Node
	// OnClosed runs once the dialog has finished closing.
	OnClosed func()
}

// popupZoomDuration is how long a dialog that a picture grows into takes to
// fade in or out.
const popupZoomDuration = 220 * time.Millisecond

// adwPopup renders a unified modal popup following the Transfers dialog chrome:
// Bare nsui.Dialog, Sidebar matte surface, 48pt header bar (or immersive
// floating close/back button), and an optional bottom action bar.
func (a *App) adwPopup(cx *core.Scope, spec adwPopupSpec) core.Node {
	fullScreenMobile := func() bool {
		return spec.MobileFullScreen && a.isMobileLayout()
	}
	arrow := func() bool { return fullScreenMobile() && !a.verticalBar.holdsBack() }
	label := spec.Label
	labelFunc := spec.LabelFunc
	if labelFunc == nil && label == "" {
		if spec.TitleFunc != nil {
			labelFunc = spec.TitleFunc
		} else {
			label = spec.Title
		}
	}
	closeDialog := func() {
		if spec.OnOpenChange != nil {
			spec.OnOpenChange(false, 0)
		}
	}
	handleBack := func() {
		if a.cancelTopPendingLoad() {
			return
		}
		if spec.OnBack != nil && spec.OnBack() {
			return
		}
		closeDialog()
	}

	body := a.catchBoundary("dialog body", nil, func(*core.Scope) core.Node {
		return core.Group(spec.Body)
	})
	var children []core.Node
	if spec.Immersive {
		stageChildren := make([]core.Node, 0, len(spec.Overlay)+3)
		stageChildren = append(stageChildren, body)
		stageChildren = append(stageChildren, spec.Overlay...)
		stageChildren = append(stageChildren, core.Show{
			When: func() bool { return !fullScreenMobile() },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						Position: core.Absolute,
						Top:      core.Pt(uiPt(headerBackInset)),
						Right:    core.Pt(uiPt(10)),
					},
					Children: []core.Node{a.adwCloseButton(cx, closeDialog)},
				}
			},
		})
		if spec.MobileFullScreen && !spec.CustomMobileBack {
			stageChildren = append(stageChildren, core.Show{
				When: arrow,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Position: core.Absolute,
							Top:      core.Pt(uiPt(headerBackInset)),
							Left:     core.Pt(uiPt(headerBackInset)),
						},
						Children: []core.Node{a.adwFloatingBackButton(cx, handleBack)},
					}
				},
			})
		}
		children = append(children, core.View{
			Style: core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FlexBasis:  core.Pt(0),
				MinHeight:  core.Pt(0),
				Position:   core.Relative,
				Direction:  core.Column,
			},
			Children: stageChildren,
		})
	} else {
		headerRight := make([]core.Node, 0, len(spec.HeaderExtra)+1)
		headerRight = append(headerRight, spec.HeaderExtra...)
		headerRight = append(headerRight, core.Show{
			When: func() bool { return !fullScreenMobile() },
			Then: func(cx *core.Scope) core.Node { return a.adwCloseButton(cx, closeDialog) },
		})

		headerBar := core.View{
			StyleFunc: func() core.Style {
				p := a.roles()
				pad := core.Edges{Left: uiPt(16), Right: uiPt(8)}
				if fullScreenMobile() {
					pad.Right = uiPt(12)
				}
				if arrow() {
					pad.Left = uiPt(headerBackInset)
				}
				return core.Style{
					Height:         core.Pt(uiPt(headerBarHeight)),
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        pad,
					Gap:            uiPt(8),
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    p.Hairline,
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
					Children: []core.Node{
						core.Show{
							When: arrow,
							Then: func(cx *core.Scope) core.Node {
								return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, handleBack)
							},
						},
						core.Text{
							Content:               spec.Title,
							ContentFunc:           spec.TitleFunc,
							MaxLines:              1,
							MaxFontSizeMultiplier: chromeMaxFontScale,
							StyleFunc: func() core.Style {
								return core.Style{
									FlexGrow:   1,
									MinWidth:   core.Pt(0),
									FontSize:   uiPt(14.5),
									FontWeight: core.FontWeightBold,
									Color:      a.roles().Text,
								}
							},
						},
					},
				},
				core.View{
					Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexShrink: core.NoShrink},
					Children: headerRight,
				},
			},
		}
		children = make([]core.Node, 0, 3)
		if spec.FullScreen != nil {
			children = append(children, core.Show{
				When: func() bool { return !spec.FullScreen() },
				Then: func(*core.Scope) core.Node { return headerBar },
			})
		} else {
			children = append(children, headerBar)
		}
		if spec.Height > 0 || spec.SizeFunc != nil || spec.MobileFullScreen {
			children = append(children, body)
		} else {
			// A card as tall as its content scrolls it where the window is
			// too short, so the footer stays in reach.
			children = append(children, core.Scroll{
				Style:    core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
				Behavior: core.ScrollBehavior{NoBounces: true, KeyboardShouldPersistTaps: core.KeyboardTapsHandled},
				Children: []core.Node{body},
			})
		}
	}
	if len(spec.Footer) > 0 {
		footerBar := core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
					Gap:            uiPt(8),
					Padding:        core.Edges{Left: uiPt(16), Top: uiPt(10), Right: uiPt(16), Bottom: uiPt(12)},
					Borders:        core.Edges{Top: 1},
					BorderColor:    a.roles().Hairline,
				}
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
		// The page brings the button along as it slides in and out.
		children = append(children, core.Show{
			When: func() bool {
				return fullScreenMobile() && a.verticalBar.holdsBack() && (spec.FullScreen == nil || !spec.FullScreen())
			},
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						at := a.verticalBar.back.Get()
						return core.Style{Position: core.Absolute, Left: core.Pt(at.X), Top: core.Pt(at.Y)}
					},
					Children: []core.Node{a.barBackButton(cx, func() string { return locales.CommonBack(cx) }, handleBack)},
				}
			},
		})
	}

	buildDialog := func(mobileFull, zoom bool, onClose, onPreviewed func()) core.Node {
		var slideW core.Points
		if a.rawWidth != nil {
			slideW = core.Points(a.rawWidth.GetUntracked())
		}
		if slideW <= 0 {
			slideW = core.Untracked(cx, cx.Env().Window).Width
		}
		if slideW <= 0 {
			slideW = uiPt(480)
		}
		scrimRef := new(core.Ref)
		backdropBG := core.RGBA(0x000000, 0.28)
		var before []core.Node
		if mobileFull {
			// Render the mobile scrim as a tracked layer in Before so Android's
			// predictive back fades it smoothly with the gesture instead of
			// popping off when the modal unmounts.
			backdropBG = core.Transparent
			before = []core.Node{core.View{
				Ref:           scrimRef,
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:   core.Absolute,
					Top:        core.Pt(0),
					Right:      core.Pt(0),
					Bottom:     core.Pt(0),
					Left:       core.Pt(0),
					Background: core.RGBA(0x000000, 0.28),
				},
			}}
		}
		usePopupBack := !mobileFull && !zoom
		var backProgress *core.Signal[float32]
		var backDragging *core.Signal[bool]
		if usePopupBack {
			backProgress = core.NewSignal[float32](cx, 0)
			backDragging = core.NewSignal(cx, false)
		}
		popupTransition := func() core.Transition {
			props := core.TransitionOpacity | core.TransitionTransform
			if spec.FullScreen != nil {
				props |= core.TransitionBorder | core.TransitionShadow | core.TransitionBackground
			}
			dur := motionNormal
			switch {
			case zoom:
				dur = popupZoomDuration
			case mobileFull:
				dur = navSlideDuration
			}
			return core.Transition{
				Duration:   dur,
				Easing:     snappyCurve,
				Properties: props,
			}
		}()
		return base.Dialog{
			Open:         spec.Open,
			OnOpenChange: spec.OnOpenChange,
			OnClose:      onClose,
			OnCancel: func() {
				if cx.Env().KeyboardHeight() > 0 {
					cx.DismissKeyboard()
					return
				}
				handleBack()
			},
			NoCloseOnEscape: true,
			Android:         core.AndroidModalProps{StatusBarTranslucent: mobileFull},
			Animation:       core.ModalNone,
			Label:           label,
			LabelFunc:       labelFunc,
			BackdropStyle: core.Style{
				Background: backdropBG,
				Transition: core.Transition{
					Duration:   170 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity,
				},
			},
			BackdropStartingStyle: core.Style{Opacity: core.Alpha(0)},
			BackdropEndingStyle:   core.Style{Opacity: core.Alpha(0)},
			Before:                before,
			After:                 spec.Layer,
			LayerStyle: func() core.Style {
				s := core.Style{
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
				if spec.FullScreen == nil && !spec.MobileFullScreen {
					s.Padding = core.Edges{Left: uiPt(24), Right: uiPt(24)}
				}
				return s
			}(),
			PopupStyle: func() core.Style {
				st := core.Style{Overflow: core.Hidden}
				if !usePopupBack {
					st.Transition = popupTransition
				}
				return st
			}(),
			StartingStyle: func() core.Style {
				if zoom {
					return core.Style{Opacity: core.Alpha(0)}
				}
				if mobileFull {
					return core.Style{
						Transform: core.Transform{TranslateX: slideW},
					}
				}
				return core.Style{
					Opacity:   core.Alpha(0),
					Transform: core.Transform{Scale: 0.92, TranslateY: uiPt(14)},
				}
			}(),
			EndingStyle: func() core.Style {
				if zoom {
					return core.Style{Opacity: core.Alpha(0)}
				}
				if mobileFull {
					return core.Style{
						Transform: core.Transform{TranslateX: slideW},
					}
				}
				if isMobilePlatform(cx) {
					// Continue strictly downward, smaller, and fading out from
					// the predictive-back preview pose (max TranslateY 24pt,
					// Scale 0.95, Opacity 0.85) so closing never bounces upward.
					return core.Style{
						Opacity:   core.Alpha(0),
						Transform: core.Transform{Scale: 0.90, TranslateY: uiPt(48)},
					}
				}
				return core.Style{
					Opacity:   core.Alpha(0),
					Transform: core.Transform{Scale: 0.96, TranslateY: uiPt(6)},
				}
			}(),
			PopupStyleFunc: func() core.Style {
				p := a.roles()
				if spec.FullScreen != nil && spec.FullScreen() {
					return core.Style{
						Width:        core.Pct(100),
						Height:       core.Pct(100),
						FlexShrink:   core.NoShrink,
						Direction:    core.Column,
						CornerRadius: 0,
						BorderCurve:  core.BorderCurveContinuous,
						BorderWidth:  0,
						Background:   p.Rail,
						BorderColor:  core.Transparent,
						Color:        p.Text,
						Shadows:      []core.BoxShadow{{Color: core.Transparent}},
						Transition:   popupTransition,
					}
				}
				if fullScreenMobile() {
					return core.Style{
						Width:        core.Pct(100),
						Height:       core.Pct(100),
						FlexShrink:   core.NoShrink,
						Direction:    core.Column,
						CornerRadius: 0,
						BorderCurve:  core.BorderCurveContinuous,
						BorderWidth:  0,
						Background:   core.Transparent,
						BorderColor:  core.Transparent,
						Color:        p.Text,
						Shadows:      []core.BoxShadow{{Color: core.Transparent}},
						Transition:   popupTransition,
					}
				}
				win := cx.Env().Window()
				win.Width -= a.verticalBar.taken()
				maxW := max(uiPt(core.Points(240)), win.Width-uiPt(48))
				maxH := max(uiPt(core.Points(200)), win.Height-uiPt(48))
				// A software keyboard leaves the card the space between it and
				// the status bar.
				margin := core.EnvEdges{Bottom: core.EnvKeyboard}
				if keyboard := cx.Env().KeyboardHeight(); keyboard > 0 {
					margin.Top = core.EnvSafeArea
					maxH = max(uiPt(core.Points(120)), win.Height-core.Insets(cx).Top-keyboard-uiPt(16))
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
					Background:   p.Sidebar,
					BorderColor:  p.Border,
					Color:        p.Text,
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(12)}, Blur: uiPt(32), Color: p.Shadow}},
				}
				if h > 0 {
					st.Height = core.Pt(h)
				}
				// Center the card in what the vertical bar leaves.
				if a.verticalBar.taken() > 0 {
					st.MarginEnv.Left, st.MarginEnv.Right = core.EnvSafeArea, core.EnvSafeArea
				}
				if !usePopupBack || !backDragging.Get() {
					st.Transition = popupTransition
				}
				if usePopupBack {
					if prog := backProgress.Get(); prog > 0 {
						eased := float32(math.Sqrt(float64(prog)))
						st.Transform = core.Transform{
							Scale:      1 - 0.05*eased,
							TranslateY: uiPt(24) * core.Points(eased),
						}
						st.Opacity = core.Alpha(1 - 0.15*eased)
					}
				}
				return st
			},
			// A dialog is in front of the root view, so it hears the mouse's
			// back button itself. Fullscreen mobile dialogs also wire Android 14+
			// predictive back over the root view and close immediately once the
			// platform's gesture settles; centered popups drive their own
			// downward/shrink/fade progress so EndingStyle continues smoothly
			// in the same direction.
			Children: []core.Node{core.Func(func(dlgCx *core.Scope) core.Node {
				activeModalHostKey.Use(dlgCx).trackActiveModal(dlgCx, spec.Open, handleBack)
				popupRef := new(core.Ref)
				if mobileFull {
					dlgCx.OnBackPressWith(func() bool {
						if dlgCx.Env().KeyboardHeight() > 0 {
							dlgCx.DismissKeyboard()
							return true
						}
						handleBack()
						return true
					}, core.BackOptions{
						Takes: func() bool {
							return fullScreenMobile() && dlgCx.Env().KeyboardHeight() == 0
						},
						Preview: func() (moving, uncovered, scrim *core.Ref) {
							return popupRef, &a.rootViewRef, scrimRef
						},
						Previewed: onPreviewed,
					})
				} else if usePopupBack {
					dlgCx.Cleanup(func() {
						backDragging.Set(false)
						backProgress.Set(0)
					})
					dlgCx.OnBackPressWith(func() bool {
						if dlgCx.Env().KeyboardHeight() > 0 {
							dlgCx.DismissKeyboard()
							return true
						}
						handleBack()
						if spec.Open == nil || core.Untracked(dlgCx, spec.Open) {
							backProgress.Set(0)
						}
						return true
					}, core.BackOptions{
						OnProgress: func(p core.BackProgress) {
							if dlgCx.Env().KeyboardHeight() > 0 {
								return
							}
							switch p.Phase {
							case core.BackGestureStart, core.BackGestureMove:
								backDragging.Set(true)
								backProgress.Set(p.Progress)
							case core.BackGestureCancel:
								backDragging.Set(false)
								backProgress.Set(0)
							case core.BackGestureFinish:
								backDragging.Set(false)
							}
						},
					})
				}
				return core.View{
					Ref:         popupRef,
					OnMouseDown: func(e core.MouseButtonEvent) { a.backMouseButton(cx, e) },
					StyleFunc: func() core.Style {
						st := core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							MinHeight:  core.Pt(0),
							Direction:  core.Column,
						}
						if fullScreenMobile() {
							st.Background = a.roles().View
							bottom := core.EnvSafeArea
							if cx.Env().KeyboardHeight() > 0 {
								bottom = core.EnvKeyboard
							}
							st.PaddingEnv = core.EnvEdges{
								Top:    core.EnvSafeArea,
								Right:  core.EnvSafeArea,
								Bottom: bottom,
								Left:   core.EnvSafeArea,
							}
						}
						return st
					},
					Children: children,
				}
			})},
		}
	}

	// Dismiss the software keyboard whenever a dialog opens or closes while
	// the keyboard is up; dialogs with an AutoFocus input still take focus
	// right after mounting.
	if spec.Open != nil {
		prevOpen := core.Untracked(cx, spec.Open)
		cx.Effect(func() {
			open := spec.Open()
			if open != prevOpen && core.Untracked(cx, cx.Env().KeyboardHeight) > 0 {
				cx.DismissKeyboard()
			}
			prevOpen = open
		})
	}

	if !spec.MobileFullScreen {
		return buildDialog(false, false, spec.OnClosed, nil)
	}
	// Update dialog motion (mobile right-edge push/pop vs centered card
	// scale/fade) only while the dialog is completely closed, so rotating or
	// resizing an open dialog never remounts it or cuts off a close transition.
	// When closeMobilePopupInstant closes an open dialog, instantClose bumps
	// to unmount it immediately without playing its slide-out animation.
	mobileMotion := core.NewSignal(cx, layoutModeForWidth(cx.Env().Window().Width-a.verticalBar.taken()).isMobile())
	instantClose := core.NewSignal(cx, uint64(0))
	wasOpen := spec.Open != nil && spec.Open()
	lastInstant := a.popupInstantCloseGen
	finishInstantClose := func(m bool) {
		wasOpen = false
		lastInstant = a.popupInstantCloseGen
		mobileMotion.Set(m)
		if spec.OnClosed != nil {
			cx.Untrack(spec.OnClosed)
		}
		instantClose.Update(func(v uint64) uint64 { return v + 1 })
	}
	cx.Effect(func() {
		open := spec.Open != nil && spec.Open()
		m := a.isMobileLayout()
		if open {
			wasOpen = true
			lastInstant = a.popupInstantCloseGen
			return
		}
		if wasOpen && a.popupInstantCloseGen != lastInstant {
			finishInstantClose(m)
			return
		}
		if !wasOpen {
			mobileMotion.Set(m)
		}
	})
	return core.Dynamic(func(*core.Scope) core.Node {
		_ = instantClose.Get()
		mobile := mobileMotion.Get()
		zoom := spec.Zoom != nil && spec.Zoom()
		return buildDialog(mobile, zoom, func() {
			wasOpen = false
			mobileMotion.Set(a.isMobileLayout())
			if spec.OnClosed != nil {
				spec.OnClosed()
			}
		}, func() {
			// Batch closing and unmounting in the same commit so the dialog
			// never flashes back to visible for one frame while EndingStyle
			// starts before the effect bumps instantClose.
			cx.Batch(func() {
				a.closeMobilePopupInstant(handleBack)
				if spec.Open == nil || !core.Untracked(cx, spec.Open) {
					finishInstantClose(a.isMobileLayout())
				}
			})
		})
	})
}

// formatRoomSubtitle collapses multi-line room topics into a single line
// joined by " | " so the header bar subtitle never wraps across lines.
func formatRoomSubtitle(topic string) string {
	if topic == "" {
		return ""
	}
	normalized := strings.ReplaceAll(topic, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.ContainsRune(normalized, '\n') {
		return strings.TrimSpace(normalized)
	}
	rawLines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " | ")
}

// isImageMessage reports whether m shows a picture inline: an image or
// sticker whose shown picture this machine may decode.
func isImageMessage(m *state.Message) bool {
	return isPictureMessage(m) && showsPicture(m)
}

func isPictureMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.MediaMXC != "" && (m.MsgType == string(event.MsgImage) || m.IsSticker)
}

// isVideoMessage reports whether m shows a video this machine may play.
func isVideoMessage(m *state.Message) bool {
	return m.IsVideo() && playsMedia(m)
}

// canDecodeImage and canPlay ask mediacodec what this machine reads.
// Tests replace them to pin the answers.
var (
	canDecodeImage = mediacodec.CanDecodeImage
	canPlay        = mediacodec.CanPlay
)

// showsPicture reports whether this machine may decode the picture m
// shows inline. Only a type it certainly cannot read gives a file card, so
// a homeserver's thumbnail, whose type only its response tells, is tried.
func showsPicture(m *state.Message) bool {
	return canDecodeImage(media.MessageMediaRef(m, inlineImageMaxEdge).DecodedMIME()) != core.MediaUnsupported
}

// playsMedia reports whether the platform's player may play m's video or
// audio; only a type it certainly cannot play gives a file card.
func playsMedia(m *state.Message) bool {
	return canPlay(m.MediaMime) != core.MediaUnsupported
}

// isViewerMessage reports whether m opens in the media viewer, which steps
// through a room's pictures and videos.
func isViewerMessage(m *state.Message) bool {
	return isVideoMessage(m) || (isImageMessage(m) && !m.IsSticker)
}

func isMXCReactionKey(key string) bool {
	return strings.HasPrefix(key, "mxc://") && len(key) > len("mxc://")
}

func isAttachmentMessage(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.MediaMXC == "" {
		return false
	}
	switch m.MsgType {
	case string(event.MsgFile), string(event.MsgAudio):
		return true
	case string(event.MsgVideo):
		return !playsMedia(m)
	}
	return isPictureMessage(m) && !showsPicture(m)
}

// attachmentIcon is the glyph of m's file card, which also holds pictures
// and videos this machine cannot show.
func attachmentIcon(m *state.Message) *core.SVG {
	switch {
	case m == nil:
	case m.MsgType == string(event.MsgAudio):
		return lucide.Music()
	case m.MsgType == string(event.MsgVideo):
		return lucide.Film()
	case isPictureMessage(m):
		return lucide.Image()
	}
	return lucide.FileText()
}

func isLocationMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.Location != nil
}

// mediaCaptionOf reports whether m is a media message whose caption can be
// edited and returns its current caption, which may be empty. Matrix media
// captions keep the original filename in MediaFilename and the caption in
// Body; galleries carry their caption in Body directly. Stickers and
// locations have no captions.
func mediaCaptionOf(m *state.Message) (string, bool) {
	if m == nil || m.IsRedacted || m.IsSticker || m.Location != nil {
		return "", false
	}
	if state.IsGalleryType(m.MsgType) {
		if len(m.Gallery) == 0 {
			return "", false
		}
		if strings.TrimSpace(m.Body) == "" {
			return "", true
		}
		return m.Body, true
	}
	switch event.MessageType(m.MsgType) {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
	default:
		return "", false
	}
	if m.MediaMXC == "" && m.MediaFile == nil {
		return "", false
	}
	if m.MediaFilename != "" && strings.TrimSpace(m.Body) != "" && m.Body != m.MediaFilename {
		return m.Body, true
	}
	return "", true
}

func isMediaMessageType(msgType string) bool {
	if state.IsGalleryType(msgType) {
		return true
	}
	switch event.MessageType(msgType) {
	case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
		return true
	}
	return false
}

func formatCoordinates(loc *state.Location) string {
	return strconv.FormatFloat(loc.Latitude, 'f', -1, 64) + ", " + strconv.FormatFloat(loc.Longitude, 'f', -1, 64)
}

// locationMapURL links to OpenStreetMap because desktop systems rarely
// register a handler for geo: URIs.
func locationMapURL(loc *state.Location) string {
	lat := strconv.FormatFloat(loc.Latitude, 'f', -1, 64)
	lon := strconv.FormatFloat(loc.Longitude, 'f', -1, 64)
	return "https://www.openstreetmap.org/?mlat=" + lat + "&mlon=" + lon + "#map=16/" + lat + "/" + lon
}

// serverNoticeCard returns what a notice card shows: the reached limit and an
// administrator contact that is safe to open.
func serverNoticeCard(msgs locales.Messages, n *state.ServerNotice) (limit, contact string) {
	if n == nil {
		return "", ""
	}
	if n.Type == state.ServerNoticeUsageLimitReached {
		if n.LimitType == state.LimitTypeMonthlyActiveUser {
			limit = msgs.MsgServerNoticeMonthlyActiveUserLimit()
		} else {
			limit = msgs.MsgServerNoticeUsageLimit()
		}
	}
	if isSafeExternalURL(n.AdminContact) {
		contact = strings.TrimSpace(n.AdminContact)
	}
	return limit, contact
}

func attachmentTitle(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return msgs.PreviewFile()
	}
	if m.MediaFilename != "" {
		return m.MediaFilename
	}
	if m.Body != "" {
		return localizePreviewText(msgs, formatRoomSubtitle(state.PreviewPlainText(m.Body, m.FormattedBody)))
	}
	switch m.MsgType {
	case string(event.MsgAudio):
		return msgs.PreviewAudio()
	case string(event.MsgVideo):
		return msgs.PreviewVideo()
	default:
		return msgs.MsgAttachmentTitle()
	}
}

func attachmentMeta(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	sizeStr := formatByteSize(m.MediaSize)
	if sizeStr != "" && m.MediaMime != "" {
		return sizeStr + " · " + m.MediaMime
	}
	if sizeStr != "" {
		return sizeStr
	}
	if m.MediaMime != "" {
		return m.MediaMime
	}
	switch m.MsgType {
	case string(event.MsgAudio):
		return msgs.MsgAudioFile()
	case string(event.MsgVideo):
		return msgs.MsgVideoFile()
	default:
		return msgs.MsgFileAttachment()
	}
}

func showMessageBodyText(m *state.Message) bool {
	if m == nil {
		return false
	}
	if isLocationMessage(m) || isPollMessage(m) || (len(m.Gallery) > 0 && m.Body == "" && m.FormattedBody == "") {
		return false
	}
	if !isImageMessage(m) && !isVideoMessage(m) && !isAttachmentMessage(m) {
		return true
	}
	// For media/attachments, only show caption text if it differs from the raw filename.
	return m.Body != "" && m.MediaFilename != "" && m.Body != m.MediaFilename
}

func inlineImageBoxSizeScaled(w, h int, isSticker bool, imageScale float32, maxAvailW core.Points) (core.Points, core.Points) {
	bw, bh := inlineImageBoxSize(w, h, isSticker)
	outW, outH := scalePt(bw, imageScale), scalePt(bh, imageScale)
	if maxAvailW > 0 && outW > maxAvailW {
		return maxAvailW, outH * (maxAvailW / outW)
	}
	return outW, outH
}

// inlineImageBoxSize computes a deterministic, aspect-ratio-preserving box size
// so images reserve their exact space before decoding (zero layout shift).
func inlineImageBoxSize(w, h int, isSticker bool) (core.Points, core.Points) {
	maxW, maxH := float32(360), float32(300)
	defW, defH := uiPt(core.Points(240)), uiPt(core.Points(160))
	if isSticker {
		maxW, maxH = 180, 180
		defW, defH = uiPt(160), uiPt(160)
	}
	if w <= 0 || h <= 0 {
		return defW, defH
	}
	fw, fh := float32(w), float32(h)
	scale := float32(1.0)
	if fw > maxW {
		scale = maxW / fw
	}
	if fh*scale > maxH {
		scale = maxH / fh
	}
	outW := fw * scale
	outH := fh * scale
	if outW < 80 {
		outW = 80
	}
	if outH < 60 {
		outH = 60
	}
	return uiPt(core.Points(outW)), uiPt(core.Points(outH))
}

func isFormattedMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.DecryptionError == "" && m.UnsupportedType == "" && !m.Unrenderable && m.FormattedBody != ""
}

func plainTextHasLink(body string) bool {
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		return true
	}
	segs := mxlink.SplitBareRefs(body)
	return len(segs) > 1 || segs[0].Room != "" || segs[0].User != ""
}

func usesRichMessageBody(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable {
		return false
	}
	return isEmoteMessage(m) || m.FormattedBody != "" || plainTextHasLink(m.Body)
}

func isEmoteMessage(m *state.Message) bool {
	return m != nil && m.MsgType == string(event.MsgEmote)
}

// emoteReplacesHeader reports whether m's row drops the sender header
// because its emote names the sender. A forwarded emote names the original
// sender instead, so its row keeps the header naming who forwarded it.
func emoteReplacesHeader(m *state.Message) bool {
	return isEmoteMessage(m) && m.Forward == nil
}

func noticeFontStyle(m *state.Message) core.FontStyle {
	if m != nil && !m.IsRedacted && m.DecryptionError == "" && m.UnsupportedType == "" && !m.Unrenderable && m.MsgType == string(event.MsgNotice) {
		return core.FontStyleItalic
	}
	return core.FontStyleNormal
}

const emoteActionToken = "\uE003"

// emoteActor is who an m.emote acts out. An empty UserID is a generic label
// that links to no one.
type emoteActor struct {
	UserID id.UserID
	Name   string
	// RoomID is where UserID's name is looked up; empty for the message's
	// own room.
	RoomID id.RoomID
}

// messageEmoteActor is m's sender, or for a forward the original sender, or
// the generic label when the forward does not name one (MSC4553).
func messageEmoteActor(msgs locales.Messages, m *state.Message) emoteActor {
	fw := m.Forward
	switch {
	case fw == nil:
		return emoteActor{UserID: m.Sender, Name: statusActorFallback(m)}
	case fw.Sender == "":
		return emoteActor{Name: msgs.MsgForwardGenericActor()}
	case fw.SenderName != "":
		return emoteActor{UserID: fw.Sender, Name: fw.SenderName, RoomID: fw.RoomID}
	default:
		return emoteActor{UserID: fw.Sender, Name: string(fw.Sender), RoomID: fw.RoomID}
	}
}

// emoteDocument wraps an m.emote body in the localized emote template, with
// the actor as an "mx_emote_actor" pill so any word order works.
func emoteDocument(template string, actor emoteActor, doc textview.Document) textview.Document {
	before, after, _ := strings.Cut(template, emoteActionToken)
	prefix := emoteTemplateInlines(before, actor)
	suffix := emoteTemplateInlines(after, actor)
	blocks := slices.Clone(doc.Blocks)
	if len(prefix) > 0 {
		if p, ok := firstParagraph(blocks); ok && len(blocks) > 0 {
			p.Content = append(prefix, p.Content...)
			blocks[0] = p
		} else {
			blocks = append([]textview.Block{textview.Paragraph{Content: prefix}}, blocks...)
		}
	}
	if len(suffix) > 0 {
		if p, ok := lastParagraph(blocks); ok && len(blocks) > 0 {
			last := len(blocks) - 1
			p.Content = append(slices.Clone(p.Content), suffix...)
			blocks[last] = p
		} else {
			blocks = append(blocks, textview.Paragraph{Content: suffix})
		}
	}
	doc.Blocks = blocks
	return doc
}

func firstParagraph(blocks []textview.Block) (textview.Paragraph, bool) {
	if len(blocks) == 0 {
		return textview.Paragraph{}, false
	}
	p, ok := blocks[0].(textview.Paragraph)
	return p, ok
}

func lastParagraph(blocks []textview.Block) (textview.Paragraph, bool) {
	if len(blocks) == 0 {
		return textview.Paragraph{}, false
	}
	p, ok := blocks[len(blocks)-1].(textview.Paragraph)
	return p, ok
}

func emoteTemplateInlines(s string, actor emoteActor) []textview.Inline {
	var out []textview.Inline
	before, after, found := strings.Cut(s, pillTokenA)
	if before != "" {
		out = append(out, textview.Text{Text: before})
	}
	if !found {
		return out
	}
	if actor.UserID == "" {
		out = append(out, textview.Text{Text: actor.Name})
	} else {
		attrs := map[string]string{"user_id": string(actor.UserID)}
		if actor.RoomID != "" {
			attrs["room_id"] = string(actor.RoomID)
		}
		out = append(out, textview.Custom{
			Name:       "mx_emote_actor",
			Text:       actor.Name,
			Attributes: attrs,
		})
	}
	if after != "" {
		out = append(out, textview.Text{Text: after})
	}
	return out
}

// Split the original text so padding adds visual space without changing copied text.
func messageSpacingRuns(src string) []string {
	var runs []string
	var prevCJK, prevLatin bool
	start := 0
	for i, r := range src {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		cjk := r == 'ー' || unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo)
		fullwidth := 'Ａ' <= r && r <= 'Ｚ' || 'ａ' <= r && r <= 'ｚ'
		latin := !fullwidth && unicode.Is(unicode.Latin, r) || r >= '0' && r <= '9'
		if prevCJK && latin || prevLatin && cjk {
			runs = append(runs, src[start:i])
			start = i
		}
		prevCJK, prevLatin = cjk, latin
	}
	return append(runs, src[start:])
}

func (a *App) spacedMessageSpan(text string) core.Span {
	return core.Span{Content: text, Style: core.Style{Padding: core.Edges{Right: a.chatTextPt(uiPt(3.5))}}}
}

func messageBodyDocument(src string, formatted, autoSpacing bool, bg, fg core.Color) textview.Document {
	var doc textview.Document
	if formatted {
		doc = displayDocument(mxhtml.Parse(src))
	} else {
		doc = rewriteDocumentLinks(plainTextLinksDocument(src))
	}
	if autoSpacing {
		doc = mapDocumentInlines(doc, spaceMessageInlines)
	}
	if formatted {
		return readableDocumentColors(doc, bg, fg)
	}
	return doc
}

func spaceMessageInlines(inlines []textview.Inline) []textview.Inline {
	return mapInlineTree(inlines, func(in textview.Inline, recurse func([]textview.Inline) []textview.Inline) []textview.Inline {
		switch v := in.(type) {
		case textview.Text:
			runs := messageSpacingRuns(v.Text)
			last := len(runs) - 1
			out := make([]textview.Inline, len(runs))
			for i, run := range runs[:last] {
				out[i] = textview.Custom{Name: "spaced_text", Text: run}
			}
			out[last] = textview.Text{Text: runs[last]}
			return out
		case textview.Span:
			v.Content = recurse(v.Content)
			return []textview.Inline{v}
		case textview.Spoiler:
			v.Content = recurse(v.Content)
			return []textview.Inline{v}
		}
		return []textview.Inline{in}
	})
}

// plainTextLinksDocument turns a plain-text message containing http(s) URLs into
// a textview.Document with clickable links without interpreting Markdown syntax.
func plainTextLinksDocument(body string) textview.Document {
	lines := strings.Split(body, "\n")
	inlines := make([]textview.Inline, 0, len(lines)*2)
	for li, line := range lines {
		if li > 0 {
			inlines = append(inlines, textview.Break{})
		}
		if line == "" {
			continue
		}
		inlines = appendURLLinks(inlines, line)
	}
	return textview.Document{
		Blocks: []textview.Block{textview.Paragraph{Content: inlines}},
	}
}

// appendURLLinks appends s to out with its bare http(s) URLs as links.
func appendURLLinks(out []textview.Inline, s string) []textview.Inline {
	matches := matrix.PlainURLRe.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return append(out, textview.Text{Text: s})
	}
	pos := 0
	for _, loc := range matches {
		start, end := loc[0], loc[1]
		if start > pos {
			out = append(out, textview.Text{Text: s[pos:start]})
		}
		if end > start {
			u := s[start:end]
			out = append(out, textview.Link{
				URL:     u,
				Content: []textview.Inline{textview.Text{Text: u}},
			})
		}
		pos = end
	}
	if pos < len(s) {
		out = append(out, textview.Text{Text: s[pos:]})
	}
	return out
}

// isSafeExternalURL reports whether rawURL may be opened outside the app:
// its scheme is one the Matrix spec allows in message links.
func isSafeExternalURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "ftp", "mailto", "magnet":
		return true
	default:
		return false
	}
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(r[:maxLen-1]) + "…"
}

// formatLinkHoverTooltip returns a clear security tooltip showing the exact
// destination site and URL that clicking the link will open, or that the
// link opens nothing.
func formatLinkHoverTooltip(msgs locales.Messages, rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if !isSafeExternalURL(trimmed) {
		if trimmed == "" {
			return msgs.MsgInvalidLink()
		}
		return msgs.MsgInvalidLinkURL(truncateRunes(trimmed, 100))
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return truncateRunes(trimmed, 100)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme == "http" || scheme == "https") && u.Host != "" {
		cleanOrigin := u.Scheme + "://" + u.Host
		if trimmed == cleanOrigin || trimmed == cleanOrigin+"/" {
			return msgs.MsgOpenTarget(trimmed)
		}
		return msgs.MsgOpenHostURL(u.Host, truncateRunes(trimmed, 100))
	}
	return msgs.MsgOpenTarget(truncateRunes(trimmed, 100))
}

func formatLinkMenuOpenLabel(msgs locales.Messages, rawURL string) string {
	return msgs.MsgOpenTarget(truncateRunes(strings.TrimSpace(rawURL), 48))
}

func inlinePlainText(inlines []textview.Inline) string {
	var b strings.Builder
	var walk func(items []textview.Inline)
	walk = func(items []textview.Inline) {
		for _, item := range items {
			switch v := item.(type) {
			case textview.Text:
				b.WriteString(v.Text)
			case textview.Code:
				b.WriteString(v.Code)
			case textview.Keyboard:
				b.WriteString(v.Text)
			case textview.Math:
				b.WriteString(v.TeX)
			case textview.Break:
				b.WriteByte(' ')
			case textview.Image:
				b.WriteString(v.Alt)
			case textview.Strong:
				walk(v.Content)
			case textview.Emphasis:
				walk(v.Content)
			case textview.Strikethrough:
				walk(v.Content)
			case textview.Underline:
				walk(v.Content)
			case textview.Mark:
				walk(v.Content)
			case textview.Span:
				walk(v.Content)
			case textview.Spoiler:
				walk(v.Content)
			case textview.Superscript:
				walk(v.Content)
			case textview.Subscript:
				walk(v.Content)
			case textview.Small:
				walk(v.Content)
			case textview.Link:
				walk(v.Content)
			case textview.Custom:
				if len(v.Content) > 0 {
					walk(v.Content)
				} else {
					b.WriteString(v.Text)
				}
			}
		}
	}
	walk(inlines)
	return b.String()
}

func mapDocumentInlines(doc textview.Document, mapInlines func([]textview.Inline) []textview.Inline) textview.Document {
	return mapDocument(doc, mapInlines, func(b textview.Block) textview.Block { return b })
}

// mapDocument maps the inline content of doc's blocks with mapInlines, and
// each block that holds neither inline content nor blocks with mapLeaf.
func mapDocument(doc textview.Document, mapInlines func([]textview.Inline) []textview.Inline, mapLeaf func(textview.Block) textview.Block) textview.Document {
	doc.Blocks = mapBlocks(doc.Blocks, mapInlines, mapLeaf)
	if len(doc.Footnotes) > 0 {
		out := make([]textview.Footnote, len(doc.Footnotes))
		for i, fn := range doc.Footnotes {
			fn.Children = mapBlocks(fn.Children, mapInlines, mapLeaf)
			out[i] = fn
		}
		doc.Footnotes = out
	}
	return doc
}

func mapBlocks(blocks []textview.Block, mapInlines func([]textview.Inline) []textview.Inline, mapLeaf func(textview.Block) textview.Block) []textview.Block {
	if len(blocks) == 0 {
		return blocks
	}
	out := make([]textview.Block, len(blocks))
	for i, blk := range blocks {
		switch b := blk.(type) {
		case textview.Paragraph:
			b.Content = mapInlines(b.Content)
			out[i] = b
		case textview.Heading:
			b.Content = mapInlines(b.Content)
			out[i] = b
		case textview.Blockquote:
			b.Children = mapBlocks(b.Children, mapInlines, mapLeaf)
			out[i] = b
		case textview.List:
			items := make([]textview.ListItem, len(b.Items))
			for j, it := range b.Items {
				it.Children = mapBlocks(it.Children, mapInlines, mapLeaf)
				items[j] = it
			}
			b.Items = items
			out[i] = b
		case textview.Table:
			head := make([]textview.TableCell, len(b.Head))
			for j, c := range b.Head {
				c.Content = mapInlines(c.Content)
				head[j] = c
			}
			b.Head = head
			rows := make([][]textview.TableCell, len(b.Rows))
			for rIdx, row := range b.Rows {
				rOut := make([]textview.TableCell, len(row))
				for cIdx, c := range row {
					c.Content = mapInlines(c.Content)
					rOut[cIdx] = c
				}
				rows[rIdx] = rOut
			}
			b.Rows = rows
			out[i] = b
		case textview.Details:
			b.Summary = mapInlines(b.Summary)
			b.Children = mapBlocks(b.Children, mapInlines, mapLeaf)
			out[i] = b
		case textview.Custom:
			b.Children = mapBlocks(b.Children, mapInlines, mapLeaf)
			b.Content = mapInlines(b.Content)
			out[i] = b
		default:
			out[i] = mapLeaf(blk)
		}
	}
	return out
}

func mapInlineTree(inlines []textview.Inline, leaf func(textview.Inline, func([]textview.Inline) []textview.Inline) []textview.Inline) []textview.Inline {
	if len(inlines) == 0 {
		return inlines
	}
	var recurse func([]textview.Inline) []textview.Inline
	recurse = func(items []textview.Inline) []textview.Inline {
		if len(items) == 0 {
			return items
		}
		out := make([]textview.Inline, 0, len(items))
		for _, in := range items {
			switch v := in.(type) {
			case textview.Strong:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Emphasis:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Strikethrough:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Underline:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Mark:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Superscript:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Subscript:
				v.Content = recurse(v.Content)
				out = append(out, v)
			case textview.Small:
				v.Content = recurse(v.Content)
				out = append(out, v)
			default:
				out = append(out, leaf(in, recurse)...)
			}
		}
		return out
	}
	return recurse(inlines)
}

func emoticonAltText(alt, title string) string {
	if s := strings.TrimSpace(alt); s != "" {
		return s
	}
	if s := strings.TrimSpace(title); s != "" {
		return s
	}
	return ":emoji:"
}

// rewriteDocumentLinks converts every textview.Link (from both bare URLs and
// Matrix HTML/Markdown links) into a Custom "link" node, which linkCustomSpan
// renders as one span with a destination-URL tooltip, and every image into
// an emoticon or its text (imageInlines).
func rewriteDocumentLinks(doc textview.Document) textview.Document {
	return mapDocumentInlines(doc, rewriteInlinesLinks)
}

// markdownDisplayDocument compacts Matrix mentions and custom MXC emoticons to
// short readable text before serializing a document as raw Markdown.
func markdownDisplayDocument(doc textview.Document) textview.Document {
	return mapDocumentInlines(doc, markdownDisplayInlines)
}

// matrixLinkInline renders a parsed Matrix link as a user or room pill.
func matrixLinkInline(link mxlink.Link, text, label string) textview.Inline {
	if link.User != "" {
		return textview.Custom{
			Name: "mx_mention",
			Text: text,
			Attributes: map[string]string{
				"user_id": string(link.User),
				"label":   label,
			},
		}
	}
	attrs := map[string]string{
		"target": link.Room,
		"label":  label,
	}
	if link.Event != "" {
		attrs["event_id"] = string(link.Event)
	}
	if len(link.Via) > 0 {
		attrs["via"] = strings.Join(link.Via, ",")
	}
	return textview.Custom{Name: "mx_room", Text: text, Attributes: attrs}
}

// linkInline renders link as a user or room pill when it is a Matrix link,
// else as a Custom "link" node. A site written without its scheme links
// over https.
func linkInline(v textview.Link) textview.Inline {
	label := inlinePlainText(v.Content)
	if label == "" {
		label = v.URL
	}
	target := matrix.CompleteLinkURL(v.URL)
	if link, ok := mxlink.Parse(target); ok {
		return matrixLinkInline(link, label, label)
	}
	return textview.Custom{
		Name:       "link",
		Text:       label,
		Attributes: map[string]string{"url": target},
	}
}

// matrixSpanInline reads the Matrix markup of a <span> or <font>:
// data-mx-color and data-mx-bg-color color it, data-mx-maths renders it as an
// inline TeX formula, and data-mx-spoiler hides it as a spoiler whose reason is
// the attribute's value.
func matrixSpanInline(s textview.Span) textview.Inline {
	s.Content = rewriteInlinesLinks(s.Content)
	if c, ok := matrixHexColor(s.Attributes["data-mx-color"]); ok {
		s.Color = c
	}
	if c, ok := matrixHexColor(s.Attributes["data-mx-bg-color"]); ok {
		s.Background = c
	}
	reason, spoiler := s.Attributes["data-mx-spoiler"]
	if !spoiler {
		return s
	}
	return textview.Spoiler{Content: []textview.Inline{s}, Reason: strings.TrimSpace(reason)}
}

// matrixHexColor parses a color as Matrix writes them: #RRGGBB.
func matrixHexColor(s string) (core.Color, bool) {
	hex, ok := strings.CutPrefix(strings.TrimSpace(s), "#")
	if !ok || len(hex) != 6 {
		return 0, false
	}
	v, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return 0, false
	}
	return core.RGB(uint32(v)), true
}

// imageInlines shows im, when its source is an mxc:// URI, as a custom
// emoticon if it carries data-mx-emoticon and as an inline image otherwise.
// The Matrix spec allows no other image sources, and loading one would
// reveal the reader's address to its host, so those show as their alt
// text or title instead, or not at all without either.
func imageInlines(im textview.Image) []textview.Inline {
	if !isMXCReactionKey(im.Src) {
		if s := emoticonAltText(im.Alt, im.Title); s != ":emoji:" {
			return []textview.Inline{textview.Text{Text: s}}
		}
		return nil
	}
	alt := emoticonAltText(im.Alt, im.Title)
	title := strings.TrimSpace(im.Title)
	if title == "" {
		title = alt
	}
	attrs := map[string]string{"src": im.Src, "alt": alt, "title": title}
	name := "mx_emoticon"
	if _, ok := im.Attributes["data-mx-emoticon"]; !ok {
		name = "mx_image"
		setImagePoints(attrs, "width", im.Width)
		setImagePoints(attrs, "height", im.Height)
	}
	return []textview.Inline{textview.Custom{Name: name, Text: alt, Attributes: attrs}}
}

// setImagePoints records l under key when it is a positive size in points.
func setImagePoints(attrs map[string]string, key string, l core.Length) {
	if p, ok := l.Points(); ok && p > 0 {
		attrs[key] = strconv.FormatFloat(float64(p), 'f', -1, 32)
	}
}

// appendBareMatrixRefs appends text to out with its bare Matrix references
// as pills.
func appendBareMatrixRefs(out []textview.Inline, text string) []textview.Inline {
	for _, seg := range mxlink.SplitBareRefs(text) {
		switch {
		case seg.User != "":
			out = append(out, matrixLinkInline(seg.Link, seg.Text, string(seg.User)))
		case seg.Room != "":
			out = append(out, matrixLinkInline(seg.Link, seg.Text, seg.Room))
		case seg.Text != "":
			out = append(out, textview.Text{Text: seg.Text})
		}
	}
	return out
}

func rewriteInlinesLinks(inlines []textview.Inline) []textview.Inline {
	return mapInlineTree(inlines, func(in textview.Inline, _ func([]textview.Inline) []textview.Inline) []textview.Inline {
		switch v := in.(type) {
		case textview.Text:
			// HTML bodies keep bare URLs as text, as composers that add
			// HTML only for mentions or formatting send them.
			var out []textview.Inline
			for _, part := range appendURLLinks(nil, v.Text) {
				switch p := part.(type) {
				case textview.Link:
					out = append(out, linkInline(p))
				case textview.Text:
					out = appendBareMatrixRefs(out, p.Text)
				}
			}
			return out
		case textview.Link:
			return []textview.Inline{linkInline(v)}
		case textview.Image:
			return imageInlines(v)
		case textview.Span:
			return []textview.Inline{matrixSpanInline(v)}
		}
		return []textview.Inline{in}
	})
}

func markdownDisplayInlines(inlines []textview.Inline) []textview.Inline {
	return mapInlineTree(inlines, func(in textview.Inline, recurse func([]textview.Inline) []textview.Inline) []textview.Inline {
		switch v := in.(type) {
		case textview.Link:
			if link, ok := mxlink.Parse(v.URL); ok {
				if strings.TrimSpace(inlinePlainText(v.Content)) != "" {
					return recurse(v.Content)
				}
				if link.User != "" {
					return []textview.Inline{textview.Text{Text: string(link.User)}}
				}
				return []textview.Inline{textview.Text{Text: link.Room}}
			}
			v.Content = recurse(v.Content)
			return []textview.Inline{v}
		case textview.Image:
			if isMXCReactionKey(v.Src) {
				return []textview.Inline{textview.Text{Text: emoticonAltText(v.Alt, v.Title)}}
			}
		case textview.Span:
			// Markdown has no colors: the span is its content.
			return recurse(v.Content)
		}
		return []textview.Inline{in}
	})
}

// messageCodeBlockMaxLines is how many lines of a code block show before it
// scrolls.
const messageCodeBlockMaxLines = 16

func (a *App) messageTextViewStyle(part textview.Part, m *state.Message, scale float32) core.Style {
	pt := func(base core.Points) core.Points { return scalePt(base, scale) }
	p := a.roles()
	textColor := p.Text
	if m != nil {
		if m.IsRedacted || m.DecryptionError != "" || m.UnsupportedType != "" {
			textColor = p.TextSubtle
		}
	}
	monoFont := a.effectiveMonoFontFamily()
	codeBase := core.Style{
		FontFamily:   monoFont,
		FontSize:     pt(uiPt(13)),
		LineHeight:   pt(uiPt(19)),
		Background:   p.Hover,
		CornerRadius: uiPt(4),
		Color:        textColor,
	}
	switch part {
	case textview.PartRoot:
		return core.Style{
			FlexGrow:       1,
			MinWidth:       core.Pt(0),
			FontSize:       pt(uiPt(14)),
			LineHeight:     pt(uiPt(21)),
			FontStyle:      noticeFontStyle(m),
			Color:          textColor,
			Gap:            uiPt(6),
			SelectionColor: p.Selection,
			Opacity:        messageBodyOpacity(m),
		}
	case textview.PartHeading:
		return core.Style{FontWeight: core.FontWeightSemibold, Color: textColor, Margin: core.Edges{Top: uiPt(4)}}
	case textview.PartHeading1:
		return core.Style{FontSize: pt(uiPt(19)), LineHeight: pt(uiPt(25)), FontWeight: core.FontWeightBold}
	case textview.PartHeading2:
		return core.Style{FontSize: pt(uiPt(17)), LineHeight: pt(uiPt(23)), FontWeight: core.FontWeightBold}
	case textview.PartHeading3:
		return core.Style{FontSize: pt(uiPt(15.5)), LineHeight: pt(uiPt(22)), FontWeight: core.FontWeightSemibold}
	case textview.PartHeading4:
		return core.Style{FontSize: pt(uiPt(14.5)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold}
	case textview.PartHeading5:
		return core.Style{FontSize: pt(uiPt(14)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold}
	case textview.PartHeading6:
		return core.Style{FontSize: pt(uiPt(14)), LineHeight: pt(uiPt(21)), FontWeight: core.FontWeightSemibold, Color: p.TextMuted}
	case textview.PartBlockquote:
		return core.Style{
			Gap:          uiPt(4),
			Padding:      core.Edges{Left: uiPt(10)},
			Borders:      core.Edges{Left: uiPt(3)},
			BorderColors: core.EdgeColors{Left: p.FillStrong},
			Color:        p.TextSecondary,
		}
	case textview.PartList:
		return core.Style{Gap: uiPt(3)}
	case textview.PartListItem:
		return core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: uiPt(6)}
	case textview.PartListMarker:
		return core.Style{Color: p.TextMuted, MinWidth: core.Pt(uiPt(14))}
	case textview.PartListItemContent:
		return core.Style{Gap: uiPt(3), FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	case textview.PartCodeBlock:
		return core.Style{
			Background:   p.Card,
			CornerRadius: uiPt(8),
			BorderWidth:  1,
			BorderColor:  p.Border,
		}
	case textview.PartCodeBlockHeader:
		return core.Style{Direction: core.Row, Gap: uiPt(4), Padding: core.All(uiPt(4)), Top: core.Pt(0), Right: core.Pt(0)}
	case textview.PartCodeBlockAction:
		return core.Style{
			FontSize:     pt(uiPt(11.5)),
			Padding:      edgesXY(uiPt(8), uiPt(2)),
			CornerRadius: uiPt(5),
			Background:   p.Hover,
			Color:        p.TextSecondary,
			Hover:        &core.Style{Color: p.Text},
		}
	case textview.PartCodeBlockScroll:
		return core.Style{Padding: edgesXY(uiPt(12), uiPt(10))}
	case textview.PartCodeBlockCode:
		return core.Style{FontFamily: monoFont, FontSize: pt(uiPt(13)), LineHeight: pt(uiPt(19)), Color: textColor}
	case textview.PartCode, textview.PartMath:
		return codeBase
	case textview.PartMathBlock:
		return core.Style{FontFamily: monoFont, FontSize: pt(uiPt(13)), LineHeight: pt(uiPt(19)), Color: textColor}
	case textview.PartKeyboard:
		return codeBase.Merge(core.Style{Background: p.Card, BorderWidth: 1, BorderColor: p.Border})
	case textview.PartStrong:
		return core.Style{FontWeight: core.FontWeightBold}
	case textview.PartEmphasis:
		return core.Style{FontStyle: core.FontStyleItalic}
	case textview.PartStrikethrough:
		return core.Style{TextDecoration: core.TextDecorationLineThrough}
	case textview.PartUnderline:
		return core.Style{TextDecoration: core.TextDecorationUnderline}
	case textview.PartMark:
		return core.Style{Background: p.Selection}
	case textview.PartSpoiler:
		return core.Style{Background: p.FillStrong, CornerRadius: uiPt(4)}
	case textview.PartLink:
		return core.Style{
			Color:          p.Accent,
			TextDecoration: core.TextDecorationUnderline,
			Cursor:         core.CursorPointer,
		}
	case textview.PartTable:
		return core.Style{BorderWidth: 1, BorderColor: p.Border, CornerRadius: uiPt(8), Overflow: core.Hidden}
	case textview.PartTableRow:
		return core.Style{Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: p.Hairline}}
	case textview.PartTableHead:
		return core.Style{Background: p.Card, Borders: core.Edges{}}
	case textview.PartTableCell:
		return core.Style{Padding: edgesXY(uiPt(10), uiPt(6))}
	case textview.PartTableHeaderCell:
		return core.Style{FontWeight: core.FontWeightSemibold}
	case textview.PartRule:
		return core.Style{Height: core.Pt(1), Background: p.Hairline, Margin: edgesXY(0, uiPt(6))}
	default:
		return core.Style{}
	}
}

// pendingMessageOpacity dims a message being sent about as far as TextMuted
// is from Text in both palettes.
const pendingMessageOpacity = 0.78

// messageBodyOpacity dims the body of a message still being sent. Opacity is
// the body's own property rather than a color its texts inherit, so links,
// pills and code dim with it and every part brightens together once sent.
func messageBodyOpacity(m *state.Message) core.Opacity {
	if m != nil && m.IsPending {
		return core.Alpha(pendingMessageOpacity)
	}
	return core.Alpha(1)
}
