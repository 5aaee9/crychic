// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"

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

// openRemoveSpaceChild confirms removing a room from a space. Where the room
// lets the space's members join without an invite, it offers to stop that too.
func (a *App) openRemoveSpaceChild(initial spaceChildRemoval) {
	if initial.Room == "" {
		return
	}
	presentActionPopup(a, "remove-space-child", initial, func(ctl *actionPopupCtl[spaceChildRemoval]) actionPopupSpec {
		cx := ctl.Cx
		revoke := core.NewSignal(cx, false)
		canRevoke := core.NewMemo(cx, func() bool {
			t := ctl.Target()
			return t.Room != "" && a.canRevokeSpaceMembers(t.Room, t.Space)
		})

		return actionPopupSpec{
			Title:   func() string { return locales.SpaceRemoveRoomTitle(cx) },
			Width:   uiPt(380),
			Timeout: spaceChildTimeout,
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string {
						t := ctl.Target()
						return locales.SpaceRemoveRoomConfirm(cx, t.RoomName, t.SpaceName)
					},
					Style: core.Style{FontSize: uiPt(13.5), Color: theme.ColorText},
				},
				core.Show{
					When: canRevoke.Get,
					Then: func(cx *core.Scope) core.Node {
						return a.adwBoxedList(cx, a.adwSwitchRowFunc(cx, func() string { return locales.SpaceRemoveRevokeMembers(cx) }, nil, revoke.Get, ctl.Busy.Get, revoke.Set))
					},
				},
			},
			ConfirmLabel: func() string { return locales.SpaceRemoveRoomAction(cx) },
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				t, svc := ctl.Target(), a.matrix
				if t.Room == "" {
					return nil, nil
				}
				revokeMembers := canRevoke.Get() && revoke.Get()
				return func(ctx context.Context) error {
						return a.removeSpaceChild(ctx, svc, t.Space, t.Room, revokeMembers)
					}, func() {
						a.showToast(locales.SpaceRemovedRoom(cx, t.RoomName, t.SpaceName))
					}
			},
			OnError: func(err error) bool {
				if errors.Is(err, matrix.ErrSpaceMembersStillAdmitted) {
					t := ctl.Target()
					a.showToast(locales.SpaceMembersStillAdmitted(cx, t.RoomName, t.SpaceName))
					ctl.Dismiss()
					return true
				}
				return false
			},
		}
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

func (a *App) spaceChildMenuItems(roomID func() id.RoomID, roomName func() string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return core.Group(a.adwMenuRows(cx, a.spaceChildActions(cx, roomID(), roomName())))
	})
}

// Use the nearest editable parent within the selected space, even for a room
// listed under several sub-spaces.
func (a *App) spaceChildActions(cx *core.Scope, childID id.RoomID, room string) []dropdownItem {
	if !a.sidebarMatrixSpace() || a.store == nil {
		return nil
	}
	a.observeRoomList()
	a.observeService()
	var spaceID id.RoomID
	for _, parent := range a.store.DirectParentsWithin(a.selectedSpace.Get(), childID) {
		if a.canEditSpaceChildren(parent) {
			spaceID = parent
			break
		}
	}
	if spaceID == "" {
		return nil
	}
	move := func(delta int) func() {
		return func() {
			svc := a.matrix
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), spaceChildTimeout)
				defer cancel()
				if err := a.moveSpaceChild(ctx, svc, spaceID, childID, delta); err != nil {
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
	items := []dropdownItem{{separator: true}}
	if a.roomSort.Get() == config.RoomSortSpace {
		siblings, index := a.store.SpaceChildSiblings(spaceID, childID)
		if index > 0 {
			items = append(items, dropdownItem{icon: lucide.ArrowUp, label: func() string { return locales.SpaceMoveUp(cx) }, onSelect: move(-1)})
		}
		if index >= 0 && index < len(siblings)-1 {
			items = append(items, dropdownItem{icon: lucide.ArrowDown, label: func() string { return locales.SpaceMoveDown(cx) }, onSelect: move(1)})
		}
	}
	parentName := a.roomName(spaceID)
	return append(items, dropdownItem{
		icon: lucide.FolderMinus, destructive: true,
		label: func() string { return locales.SpaceRemoveRoom(cx, parentName) },
		onSelect: func() {
			a.openRemoveSpaceChild(spaceChildRemoval{Space: spaceID, Room: childID, SpaceName: parentName, RoomName: room})
		},
	})
}
