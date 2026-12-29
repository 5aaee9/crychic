// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"

	"crychic/internal/theme"
)

// spaceChildTimeout bounds one change to a space's rooms, which may write
// several child events.
const spaceChildTimeout = 30 * time.Second

// removeSpaceChild unlists childID from spaceID. With revokeMembers, members
// of the space then need an invite to join the room.
func (a *App) removeSpaceChild(ctx context.Context, svc *matrix.Service, spaceID, childID id.RoomID, revokeMembers bool) error {
	if a.removeSpaceChildHook != nil {
		return a.removeSpaceChildHook(ctx, spaceID, childID, revokeMembers)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.RemoveSpaceChild(ctx, spaceID, childID, revokeMembers)
}

// canRevokeSpaceMembers reports whether roomID lets members of spaceID join
// without an invite and the user may change that.
func (a *App) canRevokeSpaceMembers(roomID, spaceID id.RoomID) bool {
	if a.canRevokeSpaceMembersHook != nil {
		return a.canRevokeSpaceMembersHook(roomID, spaceID)
	}
	return a.matrix != nil && a.matrix.CanRevokeSpaceMembers(context.Background(), roomID, spaceID)
}

// spaceChildRemoval is the room the Remove from Space dialog asks about.
type spaceChildRemoval struct {
	Space, Room         id.RoomID
	SpaceName, RoomName string
}

// removeSpaceChildDialog confirms removing a room from a space. Where the room
// lets the space's members join without an invite, it offers to stop that too.
func (a *App) removeSpaceChildDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	revoke := core.NewSignal(cx, false)
	canRevoke := core.NewSignal(cx, false)
	cx.Effect(func() {
		target := a.removeSpaceChildTarget.Get()
		cx.Untrack(func() {
			busy.Set(false)
			errText.Set("")
			revoke.Set(false)
			canRevoke.Set(target.Room != "" && a.canRevokeSpaceMembers(target.Room, target.Space))
		})
	})

	closeDialog := func() {
		if !busy.Get() {
			a.removeSpaceChildTarget.Set(spaceChildRemoval{})
		}
	}
	confirm := func() {
		target := a.removeSpaceChildTarget.Get()
		if busy.Get() || target.Room == "" {
			return
		}
		busy.Set(true)
		errText.Set("")
		revokeMembers := canRevoke.Get() && revoke.Get()
		svc := a.matrix
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), spaceChildTimeout)
			defer cancel()
			err := a.removeSpaceChild(ctx, svc, target.Space, target.Room, revokeMembers)
			cx.Post(func() {
				busy.Set(false)
				switch {
				case errors.Is(err, matrix.ErrSpaceMembersStillAdmitted):
					a.showToast(locales.SpaceMembersStillAdmitted(cx, target.RoomName, target.SpaceName))
				case err != nil:
					errText.Set(a.inlineMatrixError(locales.For(cx), err))
					return
				default:
					a.showToast(locales.SpaceRemovedRoom(cx, target.RoomName, target.SpaceName))
				}
				a.removeSpaceChildTarget.Set(spaceChildRemoval{})
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.removeSpaceChildTarget.Get().Room != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.SpaceRemoveRoomTitle(cx) },
		Width:     uiPt(380),
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							t := a.removeSpaceChildTarget.Get()
							return locales.SpaceRemoveRoomConfirm(cx, t.RoomName, t.SpaceName)
						},
						Style: core.Style{FontSize: uiPt(13.5), Color: theme.ColorText},
					},
					core.Show{
						When: canRevoke.Get,
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx, a.adwSwitchRowFunc(cx, func() string { return locales.SpaceRemoveRevokeMembers(cx) }, nil, revoke.Get, busy.Get, revoke.Set))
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
										Style:       core.Style{Color: theme.ColorDanger, FontSize: uiPt(12.5)},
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
			a.adwCompactButtonBusy(cx, func() string { return locales.SpaceRemoveRoomAction(cx) }, adwButtonDestructive, nil, busy.Get, confirm),
		},
	})
}

// moveSpaceChild moves childID by delta places in spaceID's order.
func (a *App) moveSpaceChild(ctx context.Context, svc *matrix.Service, spaceID, childID id.RoomID, delta int) error {
	if a.moveSpaceChildHook != nil {
		return a.moveSpaceChildHook(ctx, spaceID, childID, delta)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.MoveSpaceChild(ctx, spaceID, childID, delta)
}

// spaceChildMenuItems move a room within, or remove it from, the nearest
// space that lists it, the selected one or a sub-space of it, and that lets
// the user edit its rooms. Moving shows only when the sidebar follows the
// space's order. They are built when the menu opens and show nothing without
// such a space.
func (a *App) spaceChildMenuItems(roomID func() id.RoomID, roomName func() string) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		parent := core.NewMemo(cx, func() id.RoomID {
			a.observeRoomList()
			a.observeService()
			sid := a.selectedSpace.Get()
			if sid == "" || sid == state.SpaceIDHome || sid == state.SpaceIDDMs {
				return ""
			}
			for _, p := range a.store.DirectParentsWithin(sid, roomID()) {
				if a.canEditSpaceChildren(p) {
					return p
				}
			}
			return ""
		})
		parentName := func() string {
			a.observeRoomList()
			sid := parent.Get()
			name := string(sid)
			a.store.WithRLock(func(st *state.Store) {
				if r := st.Rooms[sid]; r != nil && r.Name != "" {
					name = r.Name
				}
			})
			return name
		}
		// position is the room's index among its siblings and their count.
		position := core.NewMemo(cx, func() [2]int {
			a.observeRoomList()
			if a.roomSort.Get() != config.RoomSortSpace || parent.Get() == "" {
				return [2]int{-1, 0}
			}
			items, index := a.store.SpaceChildSiblings(parent.Get(), roomID())
			return [2]int{index, len(items)}
		})
		move := func(delta int) func() {
			return func() {
				spaceID, childID, room := parent.GetUntracked(), core.Untracked(cx, roomID), core.Untracked(cx, roomName)
				svc := a.matrix
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), spaceChildTimeout)
					defer cancel()
					if err := a.moveSpaceChild(ctx, svc, spaceID, childID, delta); err != nil {
						// The menu and its scope are gone by now.
						a.postToRoot(func(rootCx *core.Scope) {
							if svc != a.matrix {
								return
							}
							a.showErrorToast(err, locales.SpaceMoveRoomFailed(rootCx, room, formatMatrixError(locales.For(rootCx), err)))
						})
					}
				}()
			}
		}
		remove := func() {
			a.removeSpaceChildTarget.Set(spaceChildRemoval{
				Space:     parent.GetUntracked(),
				Room:      core.Untracked(cx, roomID),
				SpaceName: core.Untracked(cx, parentName),
				RoomName:  core.Untracked(cx, roomName),
			})
		}
		return core.Show{
			When: func() bool { return parent.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuSeparator(),
					core.Show{
						When: func() bool { return position.Get()[0] > 0 },
						Then: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ArrowUp, func() string { return locales.SpaceMoveUp(cx) }, move(-1))
						},
					},
					core.Show{
						When: func() bool { p := position.Get(); return p[0] >= 0 && p[0] < p[1]-1 },
						Then: func(cx *core.Scope) core.Node {
							return a.adwContextMenuItemFunc(lucide.ArrowDown, func() string { return locales.SpaceMoveDown(cx) }, move(1))
						},
					},
					a.adwContextMenuDestructiveItemFunc(lucide.FolderMinus, func() string { return locales.SpaceRemoveRoom(cx, parentName()) }, remove),
				}
			},
		}
	})
}
