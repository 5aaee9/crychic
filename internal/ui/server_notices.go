// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// serverNoticeBanner shows the active notices of the selected server notices
// room: the server notice events pinned in it.
func (a *App) serverNoticeBanner(cx *core.Scope) core.Node {
	notices := func() []state.PinnedMessage {
		_, n := a.splitRoomPins(a.selectedRoom.Get())
		return n
	}
	return core.Each(notices, func(p state.PinnedMessage) id.EventID { return p.EventID }, func(cx *core.Scope, item func() state.PinnedMessage, _ func() int) core.Node {
		limit := func() string {
			l, _ := serverNoticeCard(locales.For(cx), item().ServerNotice)
			return l
		}
		contact := func() string {
			_, c := serverNoticeCard(locales.For(cx), item().ServerNotice)
			return c
		}
		title := func() string {
			if l := limit(); l != "" {
				return l
			}
			return strings.Join(strings.Fields(item().Body), " ")
		}
		return core.View{
			TestID: "server-notice-banner",
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					AlignItems:  core.AlignCenter,
					Padding:     core.Edges{Left: uiPt(12), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(6)},
					Gap:         uiPt(8),
					Background:  p.Fill,
					Borders:     core.Edges{Bottom: 1},
					BorderColor: p.Hairline,
				}
			},
			Children: []core.Node{
				core.View{
					LabelFunc: func() string { return locales.ChatJumpToServerNotice(cx) },
					Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToServerNotice(cx) }),
					OnPress: func(core.PressEvent) {
						if eid := item().EventID; eid != "" {
							a.jumpToMessage(a.selectedRoom.Get(), eid)
						}
					},
					StyleFunc: func() core.Style {
						return core.Style{
							FlexGrow:     1,
							FlexShrink:   core.Shrink(1),
							MinWidth:     core.Pt(0),
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(10),
							Padding:      edgesXY(uiPt(6), uiPt(3)),
							CornerRadius: uiPt(6),
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: a.roles().Hover},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.TriangleAlert(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: uiPt(16), FlexShrink: core.NoShrink, Color: a.roles().TextSecondary}
							},
						},
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 1},
							Children: []core.Node{
								core.Text{
									ContentFunc: title,
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
									},
								},
								core.Show{
									When: func() bool { return limit() != "" && item().Body != "" },
									Then: func(cx *core.Scope) core.Node {
										return core.Text{
											ContentFunc: func() string { return strings.Join(strings.Fields(item().Body), " ") },
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(12), Color: a.roles().TextMuted}
											},
										}
									},
								},
							},
						},
					},
				},
				core.Show{
					When: func() bool { return contact() != "" },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							TestID:    "server-notice-banner-contact",
							LabelFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
							Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), contact()) }),
							OnPress: func(core.PressEvent) {
								if u := contact(); u != "" {
									cx.OpenURL(u, nil)
								}
							},
							StyleFunc: func() core.Style {
								return core.Style{
									FlexShrink:   core.NoShrink,
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(6),
									Padding:      edgesXY(uiPt(8), uiPt(5)),
									CornerRadius: uiPt(6),
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: a.roles().Hover},
								}
							},
							Children: []core.Node{
								core.Icon{
									SVGFunc: func() *core.SVG {
										if strings.HasPrefix(strings.ToLower(contact()), "mailto:") {
											return lucide.Mail()
										}
										return lucide.ExternalLink()
									},
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(14), Color: a.roles().TextSecondary}
									},
								},
								core.Text{
									ContentFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: uiPt(12.5), Color: a.roles().Accent}
									},
								},
							},
						}
					},
				},
			},
		}
	})
}
