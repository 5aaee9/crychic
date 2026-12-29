// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"log/slog"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

func (a *App) catchBoundary(name string, key func() any, build func(*core.Scope) core.Node) core.Node {
	return core.Catch{
		Try: build,
		Fallback: func(cx *core.Scope, err error, reset func()) core.Node {
			slog.Error("UI render failed", "boundary", name, "error", err)
			// A recycled cell must not carry its fallback to the next row.
			if key != nil {
				failed := core.Untracked(cx, key)
				cx.Effect(func() {
					if key() != failed {
						reset()
					}
				})
			}
			return core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(8),
					Padding:        core.Symmetric(uiPt(6), uiPt(12)),
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.CommonUnavailable(cx) },
						StyleFunc: func() core.Style {
							return core.Style{Color: a.roles().TextSecondary, FontSize: uiPt(13)}
						},
					},
					a.adwCompactButton(cx, func() string { return locales.CommonRetry(cx) }, adwButtonRegular, reset),
				},
			}
		},
	}
}
