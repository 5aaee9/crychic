// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) spaceReadKey(spaceID id.RoomID) accountRoomKey {
	return accountRoomKey{accountID: a.activeAccountKey(), roomID: spaceID}
}

// spaceReadBusy reports whether spaceID is running Mark as Read in the
// current account.
func (a *App) spaceReadBusy(spaceID id.RoomID) bool {
	if a.spaceReadRev != nil {
		_ = a.spaceReadRev.Get()
	}
	return a.spaceReadPending[a.spaceReadKey(spaceID)]
}

func (a *App) setSpaceReadBusy(key accountRoomKey, busy bool) {
	if busy {
		a.spaceReadPending[key] = true
	} else {
		delete(a.spaceReadPending, key)
	}
	if a.spaceReadRev != nil {
		a.spaceReadRev.Update(func(n uint64) uint64 { return n + 1 })
	}
}

// spaceHasUnread reports whether the rail entry has any unread room.
func (a *App) spaceHasUnread(spaceID id.RoomID) bool {
	if a.store == nil {
		return false
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	unread := false
	a.store.WithRLock(func(st *state.Store) {
		for _, sp := range st.Spaces {
			if sp.ID == spaceID {
				unread = sp.HasUnread
				return
			}
		}
	})
	return unread
}

// spaceMarkReadMenu renders Mark as Read for a rail entry. It stays visible
// but disabled when the entry has no unread rooms or an action is running.
func (a *App) spaceMarkReadMenu(cx *core.Scope, spaceID id.RoomID, separator bool) core.Node {
	item := a.adwContextMenuItemDisabledFunc(lucide.CheckCheck, func() string { return locales.RoomMarkRead(cx) }, func() bool {
		return !a.spaceHasUnread(spaceID) || a.spaceReadBusy(spaceID)
	}, func() {
		a.markSpaceRead(spaceID)
	})
	if !separator {
		return item
	}
	return core.Group{item, a.adwContextMenuSeparator()}
}

// markSpaceRead starts marking every unread room of spaceID read. The rail
// shows progress and ignores repeat actions for the space until it finishes.
func (a *App) markSpaceRead(spaceID id.RoomID) {
	if spaceID == "" || a.spaceReadBusy(spaceID) || !a.spaceHasUnread(spaceID) {
		return
	}
	svc := a.matrix
	hook := a.markSpaceReadFn
	if svc == nil && hook == nil {
		return
	}
	key := a.spaceReadKey(spaceID)
	a.setSpaceReadBusy(key, true)
	go func() {
		var (
			res matrix.SpaceReadResult
			err error
		)
		if hook != nil {
			res, err = hook(context.Background(), spaceID)
		} else {
			res, err = svc.MarkSpaceRead(context.Background(), spaceID)
		}
		a.postToRoot(func(rootCx *core.Scope) {
			a.setSpaceReadBusy(key, false)
			// Do not show the result over another account's UI.
			if a.activeAccountKey() != key.accountID {
				return
			}
			switch {
			case err != nil:
				a.showErrorToast(err, locales.SpaceMarkReadFailed(rootCx, formatMatrixError(locales.For(rootCx), err)))
			case res.FailedRooms > 0:
				a.showToast(locales.SpaceMarkReadPartial(rootCx, res.FailedRooms))
			default:
				a.showToast(locales.SpaceMarkedRead(rootCx))
			}
		})
	}()
}
