// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

const (
	deletePreviewLineHeight = core.Points(19)
	// deletePreviewMaxHeight shows ten lines of the message to delete.
	deletePreviewMaxHeight = 10 * deletePreviewLineHeight
)

func (a *App) deleteMessageDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	closeDialog := func() {
		reason.Set("")
		errMsg.Set("")
		a.deleteTarget.Set(nil)
	}
	confirmDelete := func() {
		m := a.deleteTarget.Get()
		if m == nil || busy.Get() || a.matrix == nil {
			return
		}
		r := strings.TrimSpace(reason.Get())
		roomID, evtID := m.RoomID, m.EventID
		busy.Set(true)
		errMsg.Set("")
		svc := a.matrix
		go func() {
			err := svc.RedactMessage(context.Background(), roomID, evtID, r)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(locales.ModalDeleteFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				closeDialog()
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.deleteTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalDeleteTitle(cx) },
		Width:     uiPt(420),
		Body: []core.Node{
			core.View{
				Style: core.Style{
					Direction: core.Column,
					Padding:   core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(16)},
					Gap:       uiPt(12),
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModalDeleteDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(13),
								LineHeight: uiPt(19),
								Color:      a.roles().TextSecondary,
							}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Direction:    core.Column,
								Gap:          uiPt(6),
								Padding:      edgesXY(uiPt(12), uiPt(9)),
								CornerRadius: uiPt(10),
								Background:   p.Card,
								BorderWidth:  1,
								BorderColor:  p.Border,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row},
								Children: []core.Node{
									a.adwUserPill(cx, adwUserPillOptions{
										UserID: func() id.UserID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.Sender
											}
											return ""
										},
										RoomID: func() id.RoomID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.RoomID
											}
											return ""
										},
										FallbackName: func() string {
											if m := a.deleteTarget.Get(); m != nil {
												return m.SenderName
											}
											return ""
										},
										TestID: "delete-sender-pill",
									}),
								},
							},
							// The whole message wraps and scrolls past
							// deletePreviewMaxHeight; a short window shrinks it
							// first, so the actions stay reachable.
							core.Scroll{
								TestID: "delete-preview",
								Style:  core.Style{MaxHeight: core.Pt(uiPt(deletePreviewMaxHeight)), MinHeight: core.Pt(uiPt(deletePreviewLineHeight))},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if m := a.deleteTarget.Get(); m != nil {
												if strings.TrimSpace(m.Body) != "" {
													return m.Body
												}
												if m.MediaFilename != "" {
													return m.MediaFilename
												}
											}
											return ""
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(13),
												LineHeight: uiPt(deletePreviewLineHeight),
												Color:      a.roles().TextMuted,
											}
										},
									},
								},
							},
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModalDeleteReasonPlaceholder(cx) }, reason, false, confirmDelete),
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButtonBusy(cx, func() string { return locales.MsgDelete(cx) }, adwButtonDestructive, nil, busy.Get, confirmDelete),
		},
	})
}
