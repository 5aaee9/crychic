// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"

	"crychic/internal/theme"
)

// loginTokenEntry is the login step that takes a one-time code made on a
// device that is already logged in.
func (a *App) loginTokenEntry(cx *core.Scope, code *core.Signal[string], busy func() bool, submit func()) core.Node {
	return core.View{
		Style: core.Style{Gap: uiPt(18)},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.LoginTokenEntryDesc(cx) },
				Style:       core.Style{FontSize: uiPt(13), Color: theme.ColorTextSecondary, TextAlign: core.TextAlignCenter},
			},
			a.adwBoxedList(cx,
				withTestID(a.adwEntryRowFunc(cx, func() string { return locales.LoginTokenLabel(cx) }, nil, code, false, submit), "login-token-entry"),
			),
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter},
				Children: []core.Node{
					withTestID(a.adwPillButtonBusy(cx, func() string { return locales.LoginLogIn(cx) }, adwButtonSuggested, busy, submit), "login-token-submit"),
				},
			},
		},
	}
}
