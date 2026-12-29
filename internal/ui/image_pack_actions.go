// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type imagePackAction struct {
	room id.RoomID
	pack matrix.RoomEmotePackStatus
}

func (a *App) openImagePackActionDialog(initial imagePackAction) {
	presentActionPopup(a, "image-pack-action", initial, func(ctl *actionPopupCtl[imagePackAction]) actionPopupSpec {
		cx := ctl.Cx
		title := func() string { return locales.ImagePackDelete(cx) }
		return actionPopupSpec{
			Title:         title,
			Gap:           uiPt(8),
			DisableCancel: true,
			Timeout:       imagePackActionTimeout,
			Body: []core.Node{
				a.imagePackImportText(func() string {
					return locales.ImagePackDeleteConfirm(cx, ctl.Target().pack.Name)
				}, false),
			},
			ConfirmLabel: title,
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				item, service := ctl.Target(), a.matrix
				if service == nil {
					return nil, nil
				}
				return func(ctx context.Context) error {
					return service.DeleteRoomImagePack(ctx, item.room, item.pack.StateKey)
				}, func() { a.showToast(locales.ImagePackDeleted(cx)) }
			},
		}
	})
}
