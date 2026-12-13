// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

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

// removeFromSpaceMenuItems removes a room from the nearest space, the selected
// one or a sub-space of it, that lists the room and lets the user edit its
// rooms. They are built when the menu opens and show nothing without such a
// space.
func (a *App) removeFromSpaceMenuItems(roomID func() id.RoomID, roomName func() string) core.Node {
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
		return core.Show{
			When: func() bool { return parent.Get() != "" },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuSeparator(),
					a.adwContextMenuDestructiveItemFunc(lucide.FolderMinus, func() string { return locales.SpaceRemoveRoom(cx, parentName()) }, func() {
						spaceID, childID := parent.GetUntracked(), core.Untracked(cx, roomID)
						room, space := core.Untracked(cx, roomName), core.Untracked(cx, parentName)
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
							defer cancel()
							err := a.removeSpaceChild(ctx, spaceID, childID)
							// The menu and its scope are gone by now.
							a.postToRoot(func(rootCx *core.Scope) {
								if err != nil {
									a.showToast(locales.SpaceRemoveRoomFailed(rootCx, room, formatMatrixError(locales.For(rootCx), err)))
									return
								}
								a.showToast(locales.SpaceRemovedRoom(rootCx, room, space))
							})
						}()
					}),
				}
			},
		}
	})
}
