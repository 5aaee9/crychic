// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/theme"
)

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
	return tooltipBubble(text, nil)
}

func (a *App) tooltipFunc(text func() string) core.Node {
	return tooltipBubble("", text)
}

func tooltipBubble(text string, textFunc func() string) core.Node {
	if text == "" && textFunc == nil {
		return nil
	}
	return core.Func(func(cx *core.Scope) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := uiRoles(cx)
				return core.Style{
					Background:   p.Popover,
					BorderWidth:  1,
					BorderColor:  p.Border,
					CornerRadius: uiPt(adwInnerRadius),
					BorderCurve:  core.BorderCurveContinuous,
					Padding:      core.Symmetric(uiPt(4), uiPt(8)),
					MaxWidth:     core.Pt(uiPt(280)),
					FontFamily:   uiOverlayFontFamily(cx),
					Shadows: []core.BoxShadow{
						{Offset: core.Point{Y: uiPt(2)}, Blur: uiPt(8), Color: p.Shadow},
					},
				}
			},
			Children: []core.Node{
				core.Text{
					Content:     text,
					ContentFunc: textFunc,
					Style: core.Style{
						Color:      theme.ColorText,
						FontSize:   uiPt(12),
						FontWeight: core.FontWeightMedium,
					},
				},
			},
		}
	})
}

func (a *App) sectionHeader(cx *core.Scope, title func() string, collapsed func() bool, setCollapsed func(bool)) core.Node {
	return a.sectionHeaderWith(cx, title, collapsed, setCollapsed, nil)
}

// sectionHeaderWith is a sectionHeader with an action before its chevron.
func (a *App) sectionHeaderWith(cx *core.Scope, title func() string, collapsed func() bool, setCollapsed func(bool), action core.Node) core.Node {
	chevron := core.Dynamic(func(cx *core.Scope) core.Node {
		ic := lucide.ChevronDown()
		if collapsed() {
			ic = lucide.ChevronRight()
		}
		return core.Icon{
			SVG:   ic,
			Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextSubtle},
		}
	})
	var trailing core.Node = chevron
	if action != nil {
		trailing = core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10)}, Children: []core.Node{action, chevron}}
	}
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
				Style: core.Style{
					FontSize:   uiPt(12),
					FontWeight: core.FontWeightBold,
					Color:      theme.ColorTextSubtle,
				},
			},
			trailing,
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

func (a *App) adwBackButton(cx *core.Scope, tip func() string, onPress func()) core.View {
	return a.adwIconButton(cx, core.Icon{Symbol: &core.Symbol{Name: "chevron.backward"}, SVGFunc: lucide.ArrowLeft}, tip, nil, onPress)
}

func (a *App) adwCopyButton(cx *core.Scope, tip func() string, onPress func()) core.View {
	return a.adwIconButton(cx, core.Icon{Symbol: &core.Symbol{Name: "doc.on.doc"}, SVGFunc: lucide.Copy}, tip, nil, onPress)
}

func (a *App) adwIconButtonFunc(cx *core.Scope, svg func() *core.SVG, tip func() string, active func() bool, onPress func()) core.View {
	return a.adwIconButton(cx, core.Icon{SVGFunc: svg}, tip, active, onPress)
}

func (a *App) adwIconButton(cx *core.Scope, icon core.Icon, tip func() string, active func() bool, onPress func()) core.View {
	// Menus and popovers own their trigger's press. Even an actionless Button would intercept it.
	var view core.View
	if onPress != nil {
		button := base.Button{OnPress: func(core.PressEvent) { onPress() }}
		if cx == nil {
			view.OnPress = button.OnPress
		} else if rendered, ok := button.Render(cx).(core.View); ok {
			view = rendered
		} else {
			panic("base.Button.Render must return core.View")
		}
	}
	view.LabelFunc = tip
	view.Tooltip = a.tooltipFunc(tip)
	view.HitSlop = rowTouchHitSlop(cx, adwIconButtonSize, 4)
	view.Selected = active
	view.StyleFunc = nil
	view.Style = core.Style{
		Width:          core.Pt(uiPt(adwIconButtonSize)),
		Height:         core.Pt(uiPt(adwIconButtonSize)),
		CornerRadius:   uiPt(nsui.RadiusControl),
		Background:     core.Transparent,
		Color:          uiNamedColor(cx, theme.RoleTextSecondary),
		FontSize:       uiPt(16),
		AlignItems:     core.AlignCenter,
		JustifyContent: core.JustifyCenter,
		Cursor:         core.CursorPointer,
		Selected:       &core.Style{Background: theme.ColorActive, Color: theme.ColorText},
		FocusVisible:   nsui.FocusRing(-2),
		Hover:          &core.Style{Background: theme.ColorHover},
		Disabled:       &core.Style{Opacity: core.Alpha(0.5), Cursor: core.CursorDefault},
	}
	view.Children = []core.Node{icon}
	return view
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
