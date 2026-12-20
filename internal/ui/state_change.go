// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// hasStateChangeDetails reports whether m's status line opens a change list.
func hasStateChangeDetails(m *state.Message) bool {
	return m != nil && m.IsStatus && (m.ServerACLChange != nil || m.PowerLevelChange != nil)
}

// stateChangeDialog lists what a server ACL or power levels event changed.
func (a *App) stateChangeDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.stateChangeTarget.Set(nil) }
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.stateChangeTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if m := a.stateChangeTarget.Get(); m != nil && m.PowerLevelChange != nil {
				return locales.StateChangePowerLevelsTitle(cx)
			}
			return locales.StateChangeServerACLTitle(cx)
		},
		Width:  uiPt(480),
		Height: uiPt(560),
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						m := a.stateChangeTarget.Get()
						var groups []core.Node
						switch {
						case m == nil:
						case m.ServerACLChange != nil:
							groups = a.serverACLChangeGroups(cx, m.ServerACLChange)
						case m.PowerLevelChange != nil:
							groups = a.powerLevelChangeGroups(cx, m)
						}
						if len(groups) == 0 {
							groups = []core.Node{core.Text{
								ContentFunc: func() string { return locales.StateChangeNoChanges(cx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted, AlignSelf: core.AlignCenter}
								},
							}}
						}
						return core.View{
							Style:    core.Style{Padding: core.All(uiPt(18)), Gap: uiPt(18)},
							Children: groups,
						}
					}),
				},
			},
		},
	})
}

func (a *App) serverACLChangeGroups(cx *core.Scope, c *state.ServerACLChange) []core.Node {
	var groups []core.Node
	add := func(title func(*core.Scope) string, servers []string) {
		if len(servers) == 0 {
			return
		}
		rows := make([]core.Node, len(servers))
		for i, s := range servers {
			rows[i] = a.serverPatternRow(s)
		}
		groups = append(groups, a.adwPreferencesGroupFunc(cx, func() string { return title(cx) }, nil, rows...))
	}
	if c.HasPrev {
		add(locales.StateChangeDenyAdded, c.DenyAdded)
		add(locales.StateChangeDenyRemoved, c.DenyRemoved)
		add(locales.StateChangeAllowAdded, c.AllowAdded)
		add(locales.StateChangeAllowRemoved, c.AllowRemoved)
	} else {
		add(locales.StateChangeDenied, c.DenyAdded)
		add(locales.StateChangeAllowed, c.AllowAdded)
	}
	if !c.HasPrev || c.IPLiteralsChanged {
		ipValue := func() string {
			if c.IPLiterals {
				return locales.StateChangeIPAllowed(cx)
			}
			return locales.StateChangeIPBlocked(cx)
		}
		groups = append(groups, a.adwBoxedList(cx,
			a.adwActionRowFunc(cx, func() string { return locales.StateChangeIPLiterals(cx) }, nil, a.stateChangeValue(ipValue), nil),
		))
	}
	return groups
}

// serverPatternRow shows one server name pattern; patterns may contain the
// * and ? wildcards, so they are shown verbatim.
func (a *App) serverPatternRow(pattern string) core.Node {
	return core.View{
		Style: core.Style{MinHeight: core.Pt(uiPt(40)), Padding: edgesXY(uiPt(14), uiPt(10)), JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Text{
				Content:    pattern,
				Selectable: core.SelectableOn,
				StyleFunc: func() core.Style {
					return core.Style{FontFamily: a.effectiveMonoFontFamily(), FontSize: uiPt(13), Color: a.roles().Text}
				},
			},
		},
	}
}

func (a *App) powerLevelChangeGroups(cx *core.Scope, m *state.Message) []core.Node {
	c := m.PowerLevelChange
	level := func(o, n int) func() string {
		return func() string {
			msgs := locales.For(cx)
			if !c.HasPrev {
				return formatPowerLevelRole(msgs, n)
			}
			return msgs.StateChangeFromTo(formatPowerLevelRole(msgs, o), formatPowerLevelRole(msgs, n))
		}
	}
	var groups []core.Node
	if len(c.Users) > 0 {
		rows := make([]core.Node, len(c.Users))
		for i, u := range c.Users {
			name := u.Name
			if name == "" {
				name = string(u.UserID)
			}
			rows[i] = a.adwActionRowFunc(cx, func() string { return name }, level(u.Old, u.New), a.adwChevronIcon(), func() {
				a.stateChangeTarget.Set(nil)
				a.openUserDetails(cx, u.UserID, m.RoomID)
			})
		}
		groups = append(groups, a.adwPreferencesGroupFunc(cx, func() string { return locales.StateChangeMembers(cx) }, nil, rows...))
	}
	if len(c.Rules) > 0 {
		rows := make([]core.Node, len(c.Rules))
		for i, r := range c.Rules {
			rows[i] = a.adwActionRowFunc(cx, func() string { return formatPowerLevelRule(locales.For(cx), r) }, level(r.Old, r.New), nil, nil)
		}
		groups = append(groups, a.adwPreferencesGroupFunc(cx, func() string { return locales.StateChangePermissions(cx) }, nil, rows...))
	}
	return groups
}

func (a *App) stateChangeValue(text func() string) core.Node {
	return core.Text{
		ContentFunc: text,
		StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
		},
	}
}
