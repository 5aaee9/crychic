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

func (a *App) imagePackActionDialog(cx *core.Scope) core.Node {
	target := a.imagePackAction
	busy := core.NewSignal(cx, false)
	problem := core.NewSignal(cx, "")
	closeDialog := func() {
		if !busy.Get() {
			target.Set(nil)
			problem.Set("")
		}
	}
	title := func() string { return locales.ImagePackDelete(cx) }
	submit := func() {
		item, service := target.Get(), a.matrix
		if item == nil || service == nil || busy.Get() {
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
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return target.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: title, Width: uiPt(400),
		Body: []core.Node{core.View{Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(8)}, Children: []core.Node{
			a.imagePackImportText(func() string {
				if item := target.Get(); item != nil {
					return locales.ImagePackDeleteConfirm(cx, item.pack.Name)
				}
				return ""
			}, false),
			a.inlineError(problem),
		}}},
		Footer: []core.Node{
			a.adwCompactButtonDisabled(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, busy.Get, closeDialog),
			a.adwCompactButtonDisabled(cx, title, adwButtonDestructive, busy.Get, submit),
		},
	})
}
