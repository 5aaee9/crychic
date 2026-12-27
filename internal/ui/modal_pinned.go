// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

func (a *App) pinnedMessagesDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.pinnedOpen.Set(false) }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.pinnedOpen.Get() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc:        func() string { return locales.ModalPinnedTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(480),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						rid := a.selectedRoom.Get()
						pins, _ := a.splitRoomPins(rid)
						if len(pins) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(uiPt(28)), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModalNoPinned(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), Color: a.roles().TextMuted}
										},
									},
								},
							}
						}
						canPin := a.canPinInRoom(rid)
						rows := make([]core.Node, 0, len(pins))
						for _, pm := range pins {
							item := pm
							var trailing core.Node
							if canPin {
								trailing = a.adwIconButtonFunc(cx, lucide.PinOff, func() string { return locales.ModalUnpinMessage(cx) }, nil, func() {
									a.togglePinMessage(rid, item.EventID)
								})
							}
							rows = append(rows, core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Padding:    edgesXY(uiPt(14), uiPt(10)),
										Gap:        uiPt(10),
										Hover:      &core.Style{Background: a.roles().Hover},
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
										OnPress: func(core.PressEvent) {
											closeDialog()
											a.jumpToMessageWithSource(rid, item.EventID, jumpSourcePinned)
										},
										Style: core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											MinWidth:   core.Pt(0),
											Gap:        uiPt(4),
											Cursor:     core.CursorPointer,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        uiPt(8),
												},
												Children: []core.Node{
													core.Show{
														When: func() bool {
															return item.Sender != "" && (item.Preview.Kind != state.PreviewIgnored || a.chatIgnoredMessagesMode().ShowsSender())
														},
														Then: func(cx *core.Scope) core.Node {
															return a.adwUserPill(cx, adwUserPillOptions{
																UserID:       func() id.UserID { return item.Sender },
																RoomID:       func() id.RoomID { return rid },
																FallbackName: func() string { return item.SenderName },
															})
														},
													},
													core.Show{
														When: func() bool { return !item.Timestamp.IsZero() },
														Then: func(tsCx *core.Scope) core.Node {
															ts := item.Timestamp.Local()
															return core.Text{
																ContentFunc: func() string { return locales.DateMonthDayTime(tsCx, ts) },
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: uiPt(11.5), Color: a.roles().TextSubtle}
																},
															}
														},
													},
												},
											},
											a.richPreviewTextView(
												func() (textview.Document, []state.PreviewThumb) {
													msgs := locales.For(cx)
													p := a.roles()
													return a.messagePreviewDoc(a.selectedRoom.Get(), item.EventID, item.Preview, formatPinnedSnippet(msgs, item), p.Card, p.TextSecondary)
												},
												2,
												func() core.Style {
													return core.Style{FontSize: uiPt(13), Color: a.roles().Text}
												},
												uiPt(16),
											),
										},
									},
									trailing,
								},
							})
						}
						return core.View{
							Style:    core.Style{Padding: core.All(uiPt(16))},
							Children: []core.Node{a.adwBoxedList(cx, rows...)},
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}
