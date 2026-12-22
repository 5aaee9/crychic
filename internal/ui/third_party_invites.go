// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/matrix/roomstate"
)

// thirdPartyInviteTestHooks stands in for the Matrix service in tests.
type thirdPartyInviteTestHooks struct {
	invites func(roomID id.RoomID) []roomstate.ThirdPartyInvite
	caps    func(roomID id.RoomID) matrix.RoomModerationCaps
	revoke  func(ctx context.Context, roomID id.RoomID, token string) error
}

func (a *App) openPendingInvitesDialog(roomID id.RoomID) {
	if roomID == "" || a.pendingInvitesRoomTarget == nil {
		return
	}
	a.pendingInvitesRoomTarget.Set(roomID)
}

func (a *App) thirdPartyInviteCaps(roomID id.RoomID) matrix.RoomModerationCaps {
	if h := a.thirdPartyInviteHooks; h != nil && h.caps != nil {
		return h.caps(roomID)
	}
	return a.roomModerationCaps(roomID)
}

func (a *App) roomPendingThirdPartyInvites(roomID id.RoomID) []roomstate.ThirdPartyInvite {
	_ = a.rev.Get()
	if roomID == "" || a.isReadOnlyRoom(roomID) {
		return nil
	}
	if h := a.thirdPartyInviteHooks; h != nil && h.invites != nil {
		return h.invites(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.RoomState().ThirdPartyInvites(context.Background(), roomID)
}

func (a *App) roomPendingThirdPartyInviteCount(roomID id.RoomID) int {
	_ = a.rev.Get()
	if roomID == "" || a.isReadOnlyRoom(roomID) {
		return 0
	}
	if h := a.thirdPartyInviteHooks; h != nil && h.invites != nil {
		return len(h.invites(roomID))
	}
	if a.matrix == nil {
		return 0
	}
	return a.matrix.RoomState().ThirdPartyInviteCount(roomID)
}

func (a *App) revokeThirdPartyInvite(ctx context.Context, svc *matrix.Service, roomID id.RoomID, token string) error {
	if h := a.thirdPartyInviteHooks; h != nil && h.revoke != nil {
		return h.revoke(ctx, roomID, token)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.RevokeThirdPartyInvite(ctx, roomID, token)
}

// pendingInvitesDialog lists active third-party invitations in a room and
// allows users with invite permission to revoke them.
func (a *App) pendingInvitesDialog(cx *core.Scope) core.Node {
	revoking := core.NewSignal(cx, "")

	closePopup := func() {
		revoking.Set("")
		a.pendingInvitesRoomTarget.Set("")
	}

	revoke := func(rid id.RoomID, inv roomstate.ThirdPartyInvite, label string) {
		if revoking.Get() != "" {
			return
		}
		revoking.Set(inv.Token)
		svc := a.matrix
		go func() {
			err := a.revokeThirdPartyInvite(context.Background(), svc, rid, inv.Token)
			cx.Post(func() {
				revoking.Set("")
				if err != nil {
					a.showErrorToast(err, locales.ModRevokeInviteFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				a.NotifyStateChanged()
				a.showToast(locales.ModInviteRevoked(cx, label))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.pendingInvitesRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc:        func() string { return locales.ModPendingInvitesTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						rid := a.pendingInvitesRoomTarget.Get()
						if rid == "" {
							return core.View{}
						}
						invites := a.roomPendingThirdPartyInvites(rid)
						if len(invites) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter, Gap: uiPt(8)},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Mail(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(28), Color: a.roles().TextSubtle}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ModNoPendingInvites(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted}
										},
									},
								},
							}
						}

						canRevoke := a.thirdPartyInviteCaps(rid).CanInvite
						rows := make([]core.Node, 0, len(invites))
						for _, item := range invites {
							inv := item
							label := func() string {
								if inv.DisplayName != "" {
									return inv.DisplayName
								}
								return locales.ModPendingInviteUnknown(cx)
							}
							var subNode core.Node
							if inv.SenderName != "" {
								senderName := inv.SenderName
								subNode = core.Text{
									ContentFunc: func() string { return locales.ModPendingInviteBy(cx, senderName) },
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
									},
								}
							}
							infoChildren := []core.Node{
								core.Text{
									ContentFunc: label,
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
									},
								},
							}
							if subNode != nil {
								infoChildren = append(infoChildren, subNode)
							}
							rowChildren := []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:          core.Pt(uiPt(34)),
											Height:         core.Pt(uiPt(34)),
											CornerRadius:   uiPt(999),
											Background:     a.roles().Hover,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											FlexShrink:     core.NoShrink,
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.Mail(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
											},
										},
									},
								},
								core.View{
									Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
									Children: infoChildren,
								},
							}
							if canRevoke {
								rowChildren = append(rowChildren, a.adwCompactButtonBusy(
									cx,
									func() string { return locales.ModRevokeInvite(cx) },
									adwButtonDestructive,
									func() bool { return revoking.Get() != "" && revoking.Get() != inv.Token },
									func() bool { return revoking.Get() == inv.Token },
									func() { revoke(rid, inv, label()) },
								))
							}
							rows = append(rows, core.View{
								TestID: "pending-invite-" + inv.Token,
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(10),
									Padding:    edgesXY(uiPt(14), uiPt(10)),
								},
								Children: rowChildren,
							})
						}

						return core.View{
							Style:    core.Style{Padding: core.All(uiPt(16))},
							Children: []core.Node{a.adwBoxedList(cx, rows...)},
						}
					}),
				},
			},
		},
	})
}
