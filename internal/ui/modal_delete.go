// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

const (
	deletePreviewLineHeight = core.Points(19)
	// deletePreviewMaxHeight shows ten lines of the message to delete.
	deletePreviewMaxHeight = 10 * deletePreviewLineHeight
)

func (a *App) openDeleteMessage(initial *state.Message) {
	if initial == nil {
		return
	}
	presentActionPopup(a, "delete-message", initial, func(ctl *actionPopupCtl[*state.Message]) actionPopupSpec {
		cx := ctl.Cx
		reason := core.NewSignal(cx, "")

		return actionPopupSpec{
			Title:   func() string { return locales.ModalDeleteTitle(cx) },
			Width:   uiPt(420),
			Padding: core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(16)},
			Gap:     uiPt(12),
			Body: []core.Node{
				core.Text{
					ContentFunc: func() string { return locales.ModalDeleteDesc(cx) },
					Style:       core.Style{FontSize: uiPt(13), LineHeight: uiPt(19), Color: theme.ColorTextSecondary},
				},
				core.View{
					Style: core.Style{
						Direction:    core.Column,
						Gap:          uiPt(6),
						Padding:      edgesXY(uiPt(12), uiPt(9)),
						CornerRadius: uiPt(10),
						Background:   theme.ColorCard,
						BorderWidth:  1,
						BorderColor:  theme.ColorBorder,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row},
							Children: []core.Node{
								a.adwUserPill(cx, adwUserPillOptions{
									UserID:       func() id.UserID { return ctl.Target().Sender },
									RoomID:       func() id.RoomID { return ctl.Target().RoomID },
									FallbackName: func() string { return ctl.Target().SenderName },
									TestID:       "delete-sender-pill",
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
										m := ctl.Target()
										if strings.TrimSpace(m.Body) != "" {
											return m.Body
										}
										return m.MediaFilename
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
					a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModalDeleteReasonPlaceholder(cx) }, reason, false, ctl.Submit),
				),
			},
			ConfirmLabel: func() string { return locales.MsgDelete(cx) },
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				m, svc := ctl.Target(), a.matrix
				if m == nil || svc == nil {
					return nil, nil
				}
				roomID, evtID, r := m.RoomID, m.EventID, strings.TrimSpace(reason.Get())
				return func(ctx context.Context) error {
					return svc.RedactMessage(ctx, roomID, evtID, r)
				}, nil
			},
			OnError: func(err error) bool {
				ctl.ErrText.Set(locales.ModalDeleteFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
				return true
			},
		}
	})
}
