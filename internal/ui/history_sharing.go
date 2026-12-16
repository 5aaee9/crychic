// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"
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

// historyHintShown reports whether the composer warns that messages sent in
// roomID may reach later invitees. A dismissal holds until the room's history
// visibility event changes.
func (a *App) historyHintShown(roomID id.RoomID) bool {
	hs := a.roomHistorySharing(roomID)
	if !hs.Shared {
		return false
	}
	if a.dismissedPinRev != nil {
		_ = a.dismissedPinRev.Get()
	}
	a.dismissedPinMu.Lock()
	defer a.dismissedPinMu.Unlock()
	if a.accountWorkspace == nil {
		return true
	}
	dismissed, ok := a.historyHints[roomID]
	return !ok || dismissed != hs.EventID
}

func (a *App) dismissHistoryHint(roomID id.RoomID) {
	hs := a.roomHistorySharing(roomID)
	a.dismissedPinMu.Lock()
	if a.accountWorkspace != nil {
		if a.historyHints == nil {
			a.historyHints = make(map[id.RoomID]id.EventID)
		}
		a.historyHints[roomID] = hs.EventID
	}
	a.dismissedPinMu.Unlock()
	if a.dismissedPinRev != nil {
		a.dismissedPinRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

// historySharingBanner sits at the top of the composer and tells the user,
// before they send, that members invited later may read their messages.
func (a *App) historySharingBanner(cx *core.Scope, cs *composerState) core.Node {
	return core.Show{
		When: func() bool { return a.historyHintShown(a.composerTargetOf(cs).Room) },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "composer-history-sharing",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         8,
						Padding:     edgesXY(12, 7),
						Background:  p.Sidebar,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Eye(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.ChatHistorySharedHint(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								MinWidth: core.Pt(0),
								FontSize: 12.5,
								Color:    a.roles().TextMuted,
							}
						},
					},
					core.View{
						TestID:    "composer-history-sharing-dismiss",
						LabelFunc: func() string { return locales.ChatDismissWarning(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatDismissWarning(cx) }),
						OnPress: func(core.PressEvent) {
							a.dismissHistoryHint(a.composerTargetOf(cs).Room)
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(24),
								Height:         core.Pt(24),
								FlexShrink:     core.NoShrink,
								CornerRadius:   999,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: a.roles().Hover},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.X(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.roles().TextMuted}
								},
							},
						},
					},
				},
			}
		},
	}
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
					Gap:        8,
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.Eye(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.roles().TextMuted, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: text,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12.5, Color: a.roles().TextMuted}
						},
					},
				},
			}
		},
	}
}
