// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

// roomListProgress reports the room list loading of sliding sync, which
// fetches rooms in batches after the first ones are shown.
func (a *App) roomListProgress() (loaded, total int, loading bool) {
	_ = a.rev.Get()
	if a.matrix == nil {
		return 0, 0, false
	}
	return a.matrix.RoomListProgress()
}

func (a *App) roomListLoading() bool {
	_, _, loading := a.roomListProgress()
	return loading
}

// roomListProgressCount is empty until the server reports the room count.
func (a *App) roomListProgressCount(cx *core.Scope) string {
	loaded, total, _ := a.roomListProgress()
	if total == 0 {
		return ""
	}
	return locales.RoomListSyncCount(cx, strconv.Itoa(loaded), strconv.Itoa(total))
}

func (a *App) roomListProgressValue() float32 {
	loaded, total, _ := a.roomListProgress()
	if total == 0 {
		return 0
	}
	return float32(loaded) / float32(total)
}

// roomListSyncPage fills the empty chat pane while the room list loads.
func (a *App) roomListSyncPage(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(uiPt(36)),
			Gap:            uiPt(10),
		},
		Children: []core.Node{
			// Batches can be few and slow, so the ring spins rather than
			// standing still between them; the count below shows progress.
			nsui.ProgressRing{
				Indeterminate: func() bool { return true },
				Size:          uiPt(48),
				LineWidth:     uiPt(4),
				Tint:          func() core.Color { return a.roles().Accent },
			},
			core.Text{
				ContentFunc: func() string { return locales.RoomListSyncing(cx) },
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   uiPt(20),
						FontWeight: core.FontWeightBold,
						Color:      a.roles().Text,
						Margin:     core.Edges{Top: uiPt(6)},
					}
				},
			},
			core.Text{
				ContentFunc: func() string { return a.roomListProgressCount(cx) },
				StyleFunc: func() core.Style {
					return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary}
				},
			},
		},
	}
}

// roomListSyncLine is a thin progress line along the bottom edge of the room
// list header on single-pane layouts, where the chat pane is not visible. It is
// positioned absolutely so the list does not shift when it appears.
func (a *App) roomListSyncLine(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.isSinglePane() && a.roomListLoading() },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Position:   core.Absolute,
						Left:       core.Pt(0),
						Bottom:     core.Pt(-1),
						Height:     core.Pt(uiPt(2)),
						Width:      core.Pct(100 * a.roomListProgressValue()),
						Background: a.roles().Accent,
					}
				},
			}
		},
	}
}
