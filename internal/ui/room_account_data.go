// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/mxerr"
)

// roomAccountDataSourceTarget is the room account data list open in
// developer mode.
type roomAccountDataSourceTarget struct {
	RoomID id.RoomID
}

func (a *App) openRoomAccountDataSource(roomID id.RoomID) {
	a.roomAccountDataTarget.Set(&roomAccountDataSourceTarget{RoomID: roomID})
}

func (a *App) getRoomAccountDataSource(ctx context.Context, svc *matrix.Service, roomID id.RoomID) (*matrix.AccountDataSource, error) {
	if a.getRoomAccountDataFn != nil {
		return a.getRoomAccountDataFn(ctx, roomID)
	}
	if svc == nil {
		return nil, mxerr.ErrClientUnavailable
	}
	return svc.GetRoomAccountDataSource(ctx, roomID)
}

func (a *App) roomAccountDataSourceDialog(cx *core.Scope) core.Node {
	return sourceListDialog(a, cx, sourceListDialogSpec[roomAccountDataSourceTarget, matrix.AccountDataSource]{
		TestID: "room-account-data-source-list",
		Target: a.roomAccountDataTarget.Get,
		Title:  func(*roomAccountDataSourceTarget) string { return locales.DetailsRoomAccountData(cx) },
		Close:  func() { a.roomAccountDataTarget.Set(nil) },
		Loader: func(target *roomAccountDataSourceTarget) func(context.Context) (*matrix.AccountDataSource, error) {
			svc := a.matrix
			roomID := target.RoomID
			return func(ctx context.Context) (*matrix.AccountDataSource, error) {
				return a.getRoomAccountDataSource(ctx, svc, roomID)
			}
		},
		Items: func(_ *roomAccountDataSourceTarget, src *matrix.AccountDataSource) []sourceListItem {
			return a.accountDataSourceItems(src)
		},
		Empty: func(*roomAccountDataSourceTarget) string { return locales.DetailsRoomAccountDataNone(cx) },
	})
}
