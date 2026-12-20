// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/matrix"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

// roomHistorySharing reports whether members invited to roomID later may read
// messages sent there now (MSC4268). It tracks sync, so the hints follow
// history visibility changes.
func (a *App) roomHistorySharing(roomID id.RoomID) matrix.HistorySharing {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if roomID == "" {
		return matrix.HistorySharing{}
	}
	if a.historySharingFn != nil {
		return a.historySharingFn(roomID)
	}
	if a.matrix == nil {
		return matrix.HistorySharing{}
	}
	return a.matrix.RoomHistorySharing(roomID)
}

// inviteHistoryHint tells the user, before they invite or approve someone,
// that the invitee may read earlier messages in roomID.
func (a *App) inviteHistoryHint(roomID func() id.RoomID, text func() string) core.Node {
	return core.Show{
		When: func() bool { return a.roomHistorySharing(roomID()).Shared },
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID: "invite-history-sharing",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(8),
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Eye(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: text,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12.5), Color: a.roles().TextMuted}
						},
					},
				},
			}
		},
	}
}
