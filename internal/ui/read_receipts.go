// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// readReceiptsPopover makes a message's read receipt stack open the list of
// users whose read position stops at that message.
func (a *App) readReceiptsPopover(cx *core.Scope, msgAt func() *state.Message, stack core.Node) core.Node {
	open := core.NewSignal(cx, false)
	receipts := func() []state.Receipt {
		if m := msgAt(); m != nil {
			return m.Receipts
		}
		return nil
	}
	roomID := func() id.RoomID {
		if m := msgAt(); m != nil && m.RoomID != "" {
			return m.RoomID
		}
		return a.selectedRoom.Get()
	}
	title := func() string { return locales.ReceiptsReadBy(cx, strconv.Itoa(len(receipts()))) }

	return core.Show{When: func() bool { return len(receipts()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return base.Popover{
			Open:         open.Get,
			OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			// Small scrolls carry the list along with the stack; once the stack
			// scrolls out of sight the list would pin to the viewport edge, so it
			// closes instead.
			OnPosition: func(p core.OverlayPosition) {
				if p.AnchorHidden {
					open.Set(false)
				}
			},
			Placement: core.PlaceTop,
			Align:     core.AlignEnd,
			Offset:    uiPt(4),
			Margin:    uiPt(8),
			LabelFunc: title,
			TestID:    "read-receipts",
			Tooltip:   a.tooltipFunc(title),
			PopupStyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Padding:      core.All(uiPt(6)),
					Gap:          uiPt(2),
					CornerRadius: uiPt(10),
					Background:   p.Popover,
					BorderWidth:  1,
					BorderColor:  p.Border,
					FontFamily:   a.effectiveUIFontFamilyOverride(),
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
				}
			},
			StyleFunc: func() core.Style {
				return core.Style{
					Padding:       edgesXY(uiPt(3), uiPt(2)),
					CornerRadius:  uiPt(999),
					Cursor:        core.CursorPointer,
					PointerEvents: a.messageContentPointerEvents(),
					Hover:         &core.Style{Background: a.roles().Hover},
				}
			},
			Trigger: stack,
			Children: []core.Node{
				core.Text{
					ContentFunc: title,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(11.5),
							FontWeight: core.FontWeightSemibold,
							Color:      a.roles().TextMuted,
							Padding:    edgesXY(uiPt(10), uiPt(4)),
						}
					},
				},
				core.Scroll{
					Style: core.Style{MaxHeight: core.Pt(uiPt(240)), MinWidth: core.Pt(uiPt(220)), MaxWidth: core.Pt(uiPt(280))},
					Children: []core.Node{
						core.Each(receipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, _ func() int) core.Node {
							return a.readReceiptRow(cx, item, func() {
								open.Set(false)
								a.openUserDetails(cx, item().UserID, roomID())
							})
						}),
					},
				},
			},
		}
	}}
}

func (a *App) readReceiptRow(cx *core.Scope, item func() state.Receipt, onPress func()) core.Node {
	name := func() string {
		if r := item(); r.Display != "" {
			return r.Display
		}
		return string(item().UserID)
	}
	return core.View{
		TestID:    "read-receipt-" + string(item().UserID),
		LabelFunc: name,
		OnPress:   func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				MinHeight:    core.Pt(uiPt(32)),
				Padding:      edgesXY(uiPt(8), uiPt(3)),
				Gap:          uiPt(8),
				CornerRadius: uiPt(7),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
				Active:       &core.Style{Background: p.Active},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						uiPt(22), uiPt(999), uiPt(9.5),
					),
				},
			},
			core.Text{
				ContentFunc: name,
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: uiPt(13), Color: a.roles().Text}
				},
			},
			core.Text{
				ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().Timestamp) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11.5), Color: a.roles().TextSubtle}
				},
			},
		},
	}
}
