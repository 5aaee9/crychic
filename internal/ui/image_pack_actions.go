// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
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
	presentPopup(a, "image-pack-action", initial, func(cx *core.Scope, current func() imagePackAction, dismiss func()) adwPopupSpec {
		busy := core.NewSignal(cx, false)
		problem := core.NewSignal(cx, "")
		closeDialog := func() {
			if !busy.Get() {
				dismiss()
			}
		}
		title := func() string { return locales.ImagePackDelete(cx) }
		submit := func() {
			item, service := current(), a.matrix
			if service == nil || busy.Get() {
				return
			}
			busy.Set(true)
			problem.Set("")
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), imagePackActionTimeout)
				defer cancel()
				err := service.DeleteRoomImagePack(ctx, item.room, item.pack.StateKey)
				cx.Post(func() {
					busy.Set(false)
					if err != nil {
						problem.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					closeDialog()
					a.showToast(locales.ImagePackDeleted(cx))
				})
			}()
		}
		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: title, Width: uiPt(400),
			Body: []core.Node{core.View{Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(8)}, Children: []core.Node{
				a.imagePackImportText(func() string {
					return locales.ImagePackDeleteConfirm(cx, current().pack.Name)
				}, false),
				a.inlineError(problem),
			}}},
			Footer: []core.Node{
				a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, busy.Get, closeDialog),
				a.adwCompactButtonDisabled(cx, title, adwButtonDestructive, busy.Get, submit),
			},
		}
	})
}
