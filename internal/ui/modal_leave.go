// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/theme"
)

func (a *App) openLeaveRoom(initial id.RoomID) {
	if initial == "" {
		return
	}
	presentActionPopup(a, "leave-room", initial, func(ctl *actionPopupCtl[id.RoomID]) actionPopupSpec {
		cx := ctl.Cx
		alsoForget := core.NewSignal(cx, false)
		joinRuleRes := core.NewResource(cx,
			func() (id.RoomID, bool) {
				if a.roomJoinRuleFn != nil || a.matrix == nil {
					return "", false
				}
				rid := ctl.Target()
				return rid, rid != ""
			},
			func(_ context.Context, rid id.RoomID, _ core.ResourceInfo) (event.JoinRule, error) {
				return a.matrix.RoomJoinRule(rid), nil
			},
		)

		isInviteOnly := func() bool {
			rid := ctl.Target()
			var rule event.JoinRule
			if a.roomJoinRuleFn != nil {
				rule = a.roomJoinRuleFn(rid)
			} else if r, ok := joinRuleRes.Get(); ok {
				rule = r
			}
			if rule == event.JoinRuleInvite || rule == event.JoinRulePrivate {
				return true
			}
			if rule != "" || a.store == nil {
				return false
			}
			var dm bool
			a.store.WithRLock(func(st *state.Store) {
				dm = st.Rooms[rid] != nil && st.Rooms[rid].IsDirect()
			})
			return dm
		}
		autoForget := func() bool {
			a.observeService()
			return a.serverCapabilities().ForgetForcedUponLeave
		}
		isSpace := func() bool {
			var space bool
			if a.store != nil {
				a.store.WithRLock(func(st *state.Store) { space = st.Rooms[ctl.Target()] != nil && st.Rooms[ctl.Target()].IsSpace })
			}
			return space
		}
		roomName := func() string {
			rid := ctl.Target()
			var name string
			if a.store != nil {
				a.store.WithRLock(func(st *state.Store) {
					if r := st.Rooms[rid]; r != nil && r.Name != "" {
						name = r.Name
					}
				})
			}
			if name == "" {
				return string(rid)
			}
			return name
		}

		return actionPopupSpec{
			Title: func() string {
				if isSpace() {
					return locales.ModalLeaveSpaceTitle(cx)
				}
				return locales.ModalLeaveRoomTitle(cx)
			},
			Width: uiPt(380),
			Gap:   uiPt(12),
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.ModalLeaveRoomConfirm(cx, roomName()) },
					Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorText},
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
							Style: core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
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
							Style: core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted},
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
							ctl.Busy.Get,
							alsoForget.Set,
						))
					},
				},
			},
			ConfirmLabel: func() string {
				if isSpace() {
					return locales.DetailsLeaveSpace(cx)
				}
				return locales.RoomLeave(cx)
			},
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				rid, name := ctl.Target(), roomName()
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
					ctl.Dismiss()
					return nil, nil
				}
				return func(ctx context.Context) error { return run(ctx, rid) }, func() {
					if forget || forced {
						a.cleanupForgottenRoomUI(rid)
						a.showToast(locales.ModalLeftAndForgotTarget(cx, name))
					} else {
						a.showToast(locales.ModalLeftTarget(cx, name))
					}
				}
			},
		}
	})
}

func (a *App) openForgetRoom(initial id.RoomID) {
	if initial == "" {
		return
	}
	presentActionPopup(a, "forget-room", initial, func(ctl *actionPopupCtl[id.RoomID]) actionPopupSpec {
		cx := ctl.Cx
		isSpace := func() bool {
			lr, ok := a.leftRoomCopy(ctl.Target())
			return ok && lr.IsSpace
		}
		roomName := func() string {
			rid := ctl.Target()
			if lr, ok := a.leftRoomCopy(rid); ok && lr.Name != "" {
				return lr.Name
			}
			return string(rid)
		}
		return actionPopupSpec{
			Title: func() string {
				if isSpace() {
					return locales.ModalForgetSpaceTitle(cx)
				}
				return locales.ModalForgetRoomTitle(cx)
			},
			Width: uiPt(380),
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.ModalForgetRoomConfirm(cx, roomName()) },
					Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorText},
				},
			},
			ConfirmLabel: func() string {
				if isSpace() {
					return locales.SpaceForget(cx)
				}
				return locales.RoomForget(cx)
			},
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				rid, name := ctl.Target(), roomName()
				var run func(context.Context, id.RoomID) error
				switch {
				case a.forgetRoomFn != nil:
					run = a.forgetRoomFn
				case a.matrix != nil:
					run = a.matrix.ForgetRoom
				default:
					ctl.Dismiss()
					return nil, nil
				}
				return func(ctx context.Context) error { return run(ctx, rid) }, func() {
					a.cleanupForgottenRoomUI(rid)
					a.showToast(locales.ModalForgotTarget(cx, name))
				}
			},
		}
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
