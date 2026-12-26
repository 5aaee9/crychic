// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

// isRoomSendBlocked reports whether the user is in rid but below its
// send-message power level, so the composer would only produce failed sends.
func (a *App) isRoomSendBlocked(rid id.RoomID) bool {
	if rid == "" || a.isReadOnlyRoom(rid) {
		return false
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if a.canSendInRoomFn != nil {
		return !a.canSendInRoomFn(rid)
	}
	return a.matrix != nil && !a.matrix.CanSendMessages(context.Background(), rid)
}

func (a *App) isSelectedRoomSendBlocked() bool {
	return a.selectedRoom != nil && a.isRoomSendBlocked(a.selectedRoom.Get())
}

// canComposeIn reports whether the user may write messages, replies, and
// edits in rid.
func (a *App) canComposeIn(rid id.RoomID) bool {
	return !a.isReadOnlyRoom(rid) && !a.isRoomSendBlocked(rid)
}

// selectedRoomComposerHidden reports whether the selected room shows a
// banner in place of the composer.
func (a *App) selectedRoomComposerHidden() bool {
	return a.isSelectedRoomReadOnly() || a.isSelectedRoomSendBlocked()
}

// sendBlockedBanner replaces a composer in a room where the user may not
// send messages. The composer stays mounted underneath, so a draft survives
// until the permission comes back.
func (a *App) sendBlockedBanner(testID string) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		return core.View{
			TestID: testID,
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Gap:         uiPt(10),
					Padding:     edgesXY(uiPt(16), uiPt(12)),
					Background:  p.Fill,
					Borders:     core.Edges{Top: 1},
					BorderColor: p.Hairline,
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.MessageSquareOff(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
					},
				},
				core.Text{
					ContentFunc: func() string { return locales.ChatSendNotPermitted(cx) },
					StyleFunc: func() core.Style {
						return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13.5), Color: a.roles().Text}
					},
				},
			},
		}
	}
}
