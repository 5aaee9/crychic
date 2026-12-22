// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

// knockTestHooks stands in for the Matrix service in tests.
type knockTestHooks struct {
	requests func(roomID id.RoomID) []matrix.KnockRequest
	caps     func(roomID id.RoomID) matrix.RoomModerationCaps
	approve  func(ctx context.Context, roomID id.RoomID, userID id.UserID) error
	deny     func(ctx context.Context, roomID id.RoomID, userID id.UserID) error
}

func (a *App) openKnockRequestsDialog(roomID id.RoomID) {
	if roomID == "" || a.knockRoomTarget == nil {
		return
	}
	a.knockRoomTarget.Set(roomID)
}

func (a *App) knockModerationCaps(roomID id.RoomID) matrix.RoomModerationCaps {
	if h := a.knockHooks; h != nil && h.caps != nil {
		return h.caps(roomID)
	}
	return a.roomModerationCaps(roomID)
}

// roomKnockRequests lists the pending requests to join roomID that the user
// can answer, by approving or by denying them, and none otherwise.
func (a *App) roomKnockRequests(roomID id.RoomID) []matrix.KnockRequest {
	_ = a.rev.Get()
	if roomID == "" {
		return nil
	}
	caps := a.knockModerationCaps(roomID)
	if !caps.CanInvite && !caps.CanKick {
		return nil
	}
	if h := a.knockHooks; h != nil && h.requests != nil {
		return h.requests(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.GetKnockRequests(context.Background(), roomID)
}

// roomKnockRequestCount counts the pending requests to join roomID that the
// user can answer, cheaply enough to run on every state change.
func (a *App) roomKnockRequestCount(roomID id.RoomID) int {
	_ = a.rev.Get()
	if roomID == "" || a.isReadOnlyRoom(roomID) {
		return 0
	}
	caps := a.knockModerationCaps(roomID)
	if !caps.CanInvite && !caps.CanKick {
		return 0
	}
	if h := a.knockHooks; h != nil && h.requests != nil {
		return len(h.requests(roomID))
	}
	if a.matrix == nil {
		return 0
	}
	return a.matrix.RoomState().KnockCount(roomID)
}

func (a *App) answerKnock(ctx context.Context, svc *matrix.Service, roomID id.RoomID, userID id.UserID, approve bool) (matrix.InviteHistoryNotice, error) {
	if h := a.knockHooks; h != nil {
		if approve && h.approve != nil {
			return "", h.approve(ctx, roomID, userID)
		}
		if !approve && h.deny != nil {
			return "", h.deny(ctx, roomID, userID)
		}
	}
	if svc == nil {
		return "", mxerr.ErrClientUnavailable
	}
	if approve {
		return svc.AcceptKnock(ctx, roomID, userID)
	}
	return "", svc.DenyKnock(ctx, roomID, userID)
}

// knockRequestsBanner tells moderators of the selected room that people are
// asking to join, and opens the requests.
func (a *App) knockRequestsBanner(cx *core.Scope) core.Node {
	count := func() int { return a.roomKnockRequestCount(a.selectedRoom.Get()) }
	review := func() { a.openKnockRequestsDialog(a.selectedRoom.Get()) }
	return core.Show{
		When: func() bool { return count() > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    "knock-requests-banner",
				LabelFunc: func() string { return locales.ChatKnockRequests(cx, count()) },
				OnPress:   func(core.PressEvent) { review() },
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: uiPt(18), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(6)},
						Gap:         uiPt(10),
						Background:  p.Fill,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
						Cursor:      core.CursorPointer,
					}
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.UserPlus(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.ChatKnockRequests(cx, count()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
						},
					},
					a.adwCompactButton(cx, func() string { return locales.ChatReviewKnockRequests(cx) }, adwButtonRegular, review),
				},
			}
		},
	}
}

// knockRequestsDialog lists the pending requests to join a room, each with
// the buttons the user's power level allows.
func (a *App) knockRequestsDialog(cx *core.Scope) core.Node {
	// answering holds the user whose request is being answered.
	answering := core.NewSignal[id.UserID](cx, "")

	closePopup := func() {
		answering.Set("")
		a.knockRoomTarget.Set("")
	}

	answer := func(rid id.RoomID, req matrix.KnockRequest, approve bool) {
		if answering.Get() != "" {
			return
		}
		answering.Set(req.UserID)
		svc := a.matrix
		go func() {
			notice, err := a.answerKnock(context.Background(), svc, rid, req.UserID, approve)
			cx.Post(func() {
				answering.Set("")
				switch {
				case err != nil && approve:
					a.showErrorToast(err, locales.ModApproveKnockFailed(cx, formatMatrixError(locales.For(cx), err)))
				case err != nil:
					a.showErrorToast(err, locales.ModDenyKnockFailed(cx, formatMatrixError(locales.For(cx), err)))
				case approve:
					a.showToast(inviteFeedback(locales.For(cx), req.DisplayName, notice, locales.ModKnockApproved(cx, req.DisplayName)))
				default:
					a.showToast(locales.ModKnockDenied(cx, req.DisplayName))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.knockRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc:        func() string { return locales.ModKnockRequestsTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(460),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						rid := a.knockRoomTarget.Get()
						if rid == "" {
							return core.View{}
						}
						requests := a.roomKnockRequests(rid)
						if len(requests) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter, Gap: uiPt(8)},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.UserCheck(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(28), Color: a.roles().TextSubtle}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ModNoKnockRequests(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted}
										},
									},
								},
							}
						}
						caps := a.knockModerationCaps(rid)

						rows := make([]core.Node, 0, len(requests))
						for _, r := range requests {
							req := r
							sub := string(req.UserID)
							if req.Reason != "" {
								sub = fmt.Sprintf("%s  |  %s", req.UserID, req.Reason)
							}
							buttons := []core.Node{}
							if caps.CanKickUser(a.memberPowerLevel(rid, req.UserID)) {
								buttons = append(buttons, a.adwCompactButtonBusy(cx, func() string { return locales.ModDenyKnock(cx) }, adwButtonRegular, nil, func() bool { return answering.Get() == req.UserID }, func() { answer(rid, req, false) }))
							}
							if caps.CanInvite {
								buttons = append(buttons, a.adwCompactButtonBusy(cx, func() string { return locales.ModApproveKnock(cx) }, adwButtonRegular, nil, func() bool { return answering.Get() == req.UserID }, func() { answer(rid, req, true) }))
							}
							rows = append(rows, core.View{
								TestID: "knock-request-" + req.UserID.Localpart(),
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(10),
									Padding:    edgesXY(uiPt(14), uiPt(10)),
								},
								Children: append([]core.Node{
									core.View{
										Role:    core.RoleButton,
										OnPress: func(core.PressEvent) { a.openUserDetails(cx, req.UserID, rid) },
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:     1,
												MinWidth:     core.Pt(0),
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												Gap:          uiPt(10),
												Margin:       core.Edges{Left: uiPt(-6)},
												Padding:      edgesXY(uiPt(6), uiPt(4)),
												CornerRadius: uiPt(8),
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: a.roles().Hover},
											}
										},
										Children: []core.Node{
											a.adwAvatar(
												cx,
												func() id.ContentURIString { return req.AvatarMXC },
												func() string { return req.Abbr },
												func() int { return req.ColorIndex },
												uiPt(34), uiPt(999), uiPt(13),
											),
											core.View{
												Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
												Children: []core.Node{
													core.Text{
														Content:  req.DisplayName,
														MaxLines: 1,
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
														},
													},
													core.Text{
														Content:  sub,
														MaxLines: 1,
														StyleFunc: func() core.Style {
															return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
														},
													},
												},
											},
										},
									},
								}, buttons...),
							})
						}

						children := []core.Node{a.adwBoxedList(cx, rows...)}
						if caps.CanInvite {
							children = append(children, a.inviteHistoryHint(func() id.RoomID { return rid }, func() string { return locales.ModKnockHistoryShared(cx) }))
						}
						return core.View{
							Style:    core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12)},
							Children: children,
						}
					}),
				},
			},
		},
	})
}
