// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// spaceChildTimeout bounds one change to a space's rooms, which may write
// several child events.
const spaceChildTimeout = 30 * time.Second

// removeSpaceChild unlists childID from spaceID.
func (a *App) removeSpaceChild(ctx context.Context, spaceID, childID id.RoomID) error {
	if a.removeSpaceChildHook != nil {
		return a.removeSpaceChildHook(ctx, spaceID, childID)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.RemoveSpaceChild(ctx, spaceID, childID)
}

// moveSpaceChild moves childID by delta places in spaceID's order.
func (a *App) moveSpaceChild(ctx context.Context, spaceID, childID id.RoomID, delta int) error {
	if a.moveSpaceChildHook != nil {
		return a.moveSpaceChildHook(ctx, spaceID, childID, delta)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.MoveSpaceChild(ctx, spaceID, childID, delta)
}

// spaceChildMenuItems move a room within, or remove it from, the nearest
// space that lists it, the selected one or a sub-space of it, and that lets
// the user edit its rooms. Moving shows only when the sidebar follows the
// space's order. They are built when the menu opens and show nothing without
// such a space.
func (a *App) spaceChildMenuItems(roomID func() id.RoomID, roomName func() string) core.Node {
	return core.Func(func(cx *core.Scope) core.Node {
		parent := core.NewMemo(cx, func() id.RoomID {
			_ = a.rev.Get()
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
			_ = a.rev.Get()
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
			_ = a.rev.Get()
			if a.roomSort.Get() != config.RoomSortSpace || parent.Get() == "" {
				return [2]int{-1, 0}
			}
			items, index := a.store.SpaceChildSiblings(parent.Get(), roomID())
			return [2]int{index, len(items)}
		})
		// run changes the space in the background. The menu and its scope are
		// gone by the time it ends.
		run := func(change func(ctx context.Context, spaceID, childID id.RoomID) error, done func(rootCx *core.Scope, room, space string, err error)) {
			spaceID, childID := parent.GetUntracked(), core.Untracked(cx, roomID)
			room, space := core.Untracked(cx, roomName), core.Untracked(cx, parentName)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), spaceChildTimeout)
				defer cancel()
				err := change(ctx, spaceID, childID)
				a.postToRoot(func(rootCx *core.Scope) { done(rootCx, room, space, err) })
			}()
		}
		move := func(delta int) func() {
			return func() {
				run(func(ctx context.Context, spaceID, childID id.RoomID) error {
					return a.moveSpaceChild(ctx, spaceID, childID, delta)
				}, func(rootCx *core.Scope, room, _ string, err error) {
					if err != nil {
						a.showToast(locales.SpaceMoveRoomFailed(rootCx, room, formatMatrixError(locales.For(rootCx), err)))
					}
				})
			}
		}
		remove := func() {
			run(a.removeSpaceChild, func(rootCx *core.Scope, room, space string, err error) {
				if err != nil {
					a.showToast(locales.SpaceRemoveRoomFailed(rootCx, room, formatMatrixError(locales.For(rootCx), err)))
					return
				}
				a.showToast(locales.SpaceRemovedRoom(rootCx, room, space))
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
