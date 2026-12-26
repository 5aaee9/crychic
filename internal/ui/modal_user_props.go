// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

func (a *App) openUserProperties(userID id.UserID) {
	if userID == "" || a.userPropsID == nil {
		return
	}
	a.userPropsID.Set(userID)
}

func (a *App) userPropertiesDialog(cx *core.Scope) core.Node {
	source := core.NewSignal(cx, "")
	loadErr := core.NewSignal(cx, "")
	cx.Effect(func() {
		uid := a.userPropsID.Get()
		cx.Untrack(func() {
			source.Set("")
			loadErr.Set("")
			if uid == "" {
				return
			}
			svc := a.matrix
			go func() {
				src, err := a.getUserProperties(context.Background(), svc, uid)
				cx.Post(func() {
					if a.userPropsID.GetUntracked() != uid {
						return
					}
					if err != nil {
						loadErr.Set(a.inlineMatrixError(locales.For(cx), err))
						return
					}
					source.Set(src)
				})
			}()
		})
	})
	closePopup := func() { a.userPropsID.Set("") }
	loading := func() bool { return a.userPropsID.Get() != "" && source.Get() == "" && loadErr.Get() == "" }
	showLoading := delayedIndicator(cx, loading)
	popup := a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.userPropsID.Get() != "" && !loading() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc:        func() string { return locales.ModalUserPropsTitle(cx) },
		Width:            uiPt(580),
		MaxHeight:        uiPt(560),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return source.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style:    core.Style{Padding: core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(16)}},
								Children: []core.Node{a.jsonSourceBlock(func() string { return source.Get() })},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(32)), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return loadErr.Get() },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), Color: a.roles().Danger}
										},
									},
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.ModalCopySource(cx) }, adwButtonRegular, func() {
				if j := source.Get(); j != "" {
					cx.SetClipboard(j)
					a.showToast(locales.SourceCopied(cx))
				}
			}),
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closePopup),
		},
	})
	return a.modalWithLoading(cx, popup, loadingOverlaySpec{
		When:     showLoading,
		Label:    func() string { return locales.ModalLoading(cx) },
		OnCancel: closePopup,
		TestID:   "user-props-loading",
	})
}
