// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func (a *App) leaveRoomDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	alsoForget := core.NewSignal(cx, false)
	joinRule := core.NewSignal[event.JoinRule](cx, "")

	cx.Effect(func() {
		rid := a.leaveRoomTarget.Get()
		alsoForget.Set(false)
		errText.Set("")
		joinRule.Set("")
		if rid == "" {
			return
		}
		if a.roomJoinRuleFn != nil {
			joinRule.Set(a.roomJoinRuleFn(rid))
			return
		}
		if a.matrix != nil {
			svc := a.matrix
			go func() {
				rule := svc.RoomJoinRule(rid)
				cx.Post(func() {
					if a.leaveRoomTarget.GetUntracked() == rid {
						joinRule.Set(rule)
					}
				})
			}()
		}
	})

	isInviteOnly := func() bool {
		rule := joinRule.Get()
		if rule == event.JoinRuleInvite || rule == event.JoinRulePrivate {
			return true
		}
		if rule != "" || a.store == nil {
			return false
		}
		rid := a.leaveRoomTarget.Get()
		var dm bool
		a.store.WithRLock(func(st *state.Store) {
			dm = st.Rooms[rid] != nil && st.Rooms[rid].IsDirect()
		})
		return dm
	}

	autoForget := func() bool {
		if a.rev != nil {
			_ = a.rev.Get()
		}
		return a.serverCapabilities().ForgetForcedUponLeave
	}

	isSpace := func() bool {
		rid := a.leaveRoomTarget.Get()
		var space bool
		if a.store != nil {
			a.store.WithRLock(func(st *state.Store) { space = st.Rooms[rid] != nil && st.Rooms[rid].IsSpace })
		}
		return space
	}

	roomName := func() string {
		rid := a.leaveRoomTarget.Get()
		if rid == "" || a.store == nil {
			return ""
		}
		var name string
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[rid]; r != nil && r.Name != "" {
				name = r.Name
			}
		})
		if name == "" {
			return string(rid)
		}
		return name
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.leaveRoomTarget.Set("")
		errText.Set("")
		alsoForget.Set(false)
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		rid := a.leaveRoomTarget.Get()
		if rid == "" {
			return
		}
		name := roomName()
		forced := autoForget()
		forget := !forced && alsoForget.Get()
		var run func(context.Context, id.RoomID) error
		switch {
		case forget && a.leaveAndForgetRoomFn != nil:
			run = a.leaveAndForgetRoomFn
		case !forget && a.leaveRoomFn != nil:
			run = a.leaveRoomFn
		case a.matrix != nil && forget:
			run = a.matrix.LeaveAndForgetRoom
		case a.matrix != nil:
			run = a.matrix.LeaveRoom
		default:
			a.leaveRoomTarget.Set("")
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := run(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.leaveRoomTarget.Set("")
				if forget || forced {
					a.cleanupForgottenRoomUI(rid)
					a.showToast(locales.ModalLeftAndForgotTarget(cx, name))
				} else {
					a.showToast(locales.ModalLeftTarget(cx, name))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.leaveRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if isSpace() {
				return locales.ModalLeaveSpaceTitle(cx)
			}
			return locales.ModalLeaveRoomTitle(cx)
		},
		Width: uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							return locales.ModalLeaveRoomConfirm(cx, roomName())
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), Color: a.roles().Text}
						},
					},
					core.Show{
						When: isInviteOnly,
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "leave-invite-only-note",
								ContentFunc: func() string {
									if isSpace() {
										return locales.ModalLeaveInviteOnlySpace(cx)
									}
									return locales.ModalLeaveInviteOnlyRoom(cx)
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
								},
							}
						},
					},
					core.Show{
						When: autoForget,
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string {
									if isSpace() {
										return locales.ModalLeaveAutoForgetSpace(cx)
									}
									return locales.ModalLeaveAutoForgetRoom(cx)
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(12.5), Color: a.roles().TextMuted}
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx, a.adwSwitchRowFunc(
								cx,
								func() string {
									if isSpace() {
										return locales.ModalLeaveAlsoForgetSpace(cx)
									}
									return locales.ModalLeaveAlsoForgetRoom(cx)
								},
								func() string { return locales.ModalLeaveAlsoForgetDesc(cx) },
								alsoForget.Get,
								busy.Get,
								alsoForget.Set,
							))
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.roles().Danger, FontSize: uiPt(12.5)}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string {
				if isSpace() {
					return locales.DetailsLeaveSpace(cx)
				}
				return locales.RoomLeave(cx)
			}, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}

func (a *App) forgetRoomDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = a.forgetRoomTarget.Get()
		errText.Set("")
	})

	isSpace := func() bool {
		rid := a.forgetRoomTarget.Get()
		lr, ok := a.leftRoomCopy(rid)
		return ok && lr.IsSpace
	}

	roomName := func() string {
		rid := a.forgetRoomTarget.Get()
		if rid == "" {
			return ""
		}
		if lr, ok := a.leftRoomCopy(rid); ok && lr.Name != "" {
			return lr.Name
		}
		return string(rid)
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.forgetRoomTarget.Set("")
		errText.Set("")
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		rid := a.forgetRoomTarget.Get()
		if rid == "" {
			return
		}
		name := roomName()
		var run func(context.Context, id.RoomID) error
		switch {
		case a.forgetRoomFn != nil:
			run = a.forgetRoomFn
		case a.matrix != nil:
			run = a.matrix.ForgetRoom
		default:
			a.forgetRoomTarget.Set("")
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := run(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				}
				a.cleanupForgottenRoomUI(rid)
				a.showToast(locales.ModalForgotTarget(cx, name))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.forgetRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if isSpace() {
				return locales.ModalForgetSpaceTitle(cx)
			}
			return locales.ModalForgetRoomTitle(cx)
		},
		Width: uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							return locales.ModalForgetRoomConfirm(cx, roomName())
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: uiPt(13.5), Color: a.roles().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(uiPt(18))},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.roles().Danger, FontSize: uiPt(12.5)}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string {
				if isSpace() {
					return locales.SpaceForget(cx)
				}
				return locales.RoomForget(cx)
			}, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}

// rejoinLeftRoom joins a previously left room or space and navigates into it.
func (a *App) rejoinLeftRoom(cx *core.Scope, rid id.RoomID, name string, isSpace bool, busy *core.Signal[bool], onSuccess func()) {
	if rid == "" || (busy != nil && busy.Get()) {
		return
	}
	var run func(context.Context, string, []string) (id.RoomID, error)
	switch {
	case a.joinRoomFn != nil:
		run = a.joinRoomFn
	case a.matrix != nil:
		run = a.matrix.JoinRoom
	default:
		return
	}
	if name == "" {
		name = string(rid)
	}
	if busy != nil {
		busy.Set(true)
	}
	go func() {
		joinedID, err := run(context.Background(), string(rid), nil)
		cx.Post(func() {
			if busy != nil {
				busy.Set(false)
			}
			if err != nil {
				a.showErrorToast(err, locales.RoomRejoinFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if onSuccess != nil {
				onSuccess()
			}
			if joinedID == "" {
				joinedID = rid
			}
			if isSpace {
				a.navigateSpace(joinedID)
			} else {
				a.navigateRoom(joinedID)
			}
			a.showToast(locales.RoomRejoined(cx, name))
		})
	}()
}
