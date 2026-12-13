// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) searchDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "search" && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "search" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc: func() string { return locales.ModalSearchTitle(cx) },
		Width:     460,
		Height:    460,
		Body:      a.searchPaneBody(cx, a.selectedRoom.Get),
	})
}

// searchPaneBody renders message search: of the room room returns in the
// right sidebar (wide windows) and the search popup (narrow windows), or of
// every room, listing recent mentions until a query is typed, when room is
// nil.
func (a *App) searchPaneBody(cx *core.Scope, room func() id.RoomID) []core.Node {
	query := core.NewSignal(cx, "")
	onServer := core.NewSignal(cx, false)
	roomID := func() id.RoomID {
		if room == nil {
			return ""
		}
		return room()
	}
	search := a.newMessageSearch(cx, roomID, query.Get, onServer.Get, room == nil)
	typed := func() bool { return strings.TrimSpace(query.Get()) != "" }

	statusText := func(text func() string, failed bool) core.Node {
		return core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(16, 24)},
			Children: []core.Node{
				core.Text{
					ContentFunc: text,
					MaxLines:    3,
					StyleFunc: func() core.Style {
						c := a.palette().Subtext0
						if failed {
							c = a.palette().Red
						}
						return core.Style{FontSize: 13, Color: c, TextAlign: core.TextAlignCenter}
					},
				},
			},
		}
	}

	return []core.Node{
		a.adwSearchField(cx, query, func() string { return locales.ModalSearchPlaceholder(cx) }, func() string { return locales.ModalSearchPlaceholder(cx) },
			true, search.now, func(s string) { query.Set(s) }, core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 6}),
		core.View{
			Style: core.Style{FlexShrink: core.NoShrink, Padding: core.Edges{Left: 12, Right: 12, Bottom: 8}},
			Children: []core.Node{
				a.adwToggleGroup(cx,
					adwToggleOption{
						LabelFunc: func() string { return locales.ModalSearchTabLocal(cx) },
						Active:    func() bool { return !onServer.Get() },
						OnPress:   func() { onServer.Set(false) },
					},
					adwToggleOption{
						LabelFunc: func() string { return locales.ModalSearchTabServer(cx) },
						Active:    onServer.Get,
						OnPress:   func() { onServer.Set(true) },
					},
				),
			},
		},
		core.Scroll{
			Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			OnScroll: func(ev core.ScrollEvent) {
				if ev.ContentSize.Height-ev.Offset.Y-ev.Size.Height < 200 {
					search.more()
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Padding: edgesXY(8, 4), Gap: 2},
					Children: []core.Node{
						core.Show{
							When: func() bool { return room == nil && !typed() && len(search.hits.Get()) > 0 },
							Then: func(cx *core.Scope) core.Node {
								return core.Text{
									ContentFunc: func() string { return locales.ModalRecentMentions(cx) },
									StyleFunc: func() core.Style {
										return core.Style{Padding: core.Edges{Left: 8, Top: 6, Right: 8, Bottom: 4}, FontSize: 12, FontWeight: core.FontWeightBold, Color: a.palette().Subtext0}
									},
								}
							},
						},
						core.Each(search.hits.Get, func(h state.SearchHit) string { return string(h.EventID) }, func(cx *core.Scope, item func() state.SearchHit, _ func() int) core.Node {
							return core.View{
								LabelFunc: func() string { return item().SenderName + ": " + item().Body },
								OnPress: func(core.PressEvent) {
									a.openSearchHit(item())
									if a.rightPopup.GetUntracked() == "search" {
										a.rightPopup.Set("")
									}
									if a.globalSearchOpen != nil {
										a.globalSearchOpen.Set(false)
									}
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Padding:      edgesXY(8, 8),
										CornerRadius: 8,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: a.palette().HoverBG},
									}
								},
								Children: []core.Node{a.searchHitRow(cx, item, room == nil)},
							}
						}),
						core.Show{
							When: search.loading.Get,
							Then: func(*core.Scope) core.Node {
								return core.View{
									Style: core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(0, 12)},
									Children: []core.Node{
										nsui.Spinner{Size: 16, LineWidth: 2, Tint: func() core.Color { return a.palette().Subtext0 }},
									},
								}
							},
						},
						core.Show{
							When: func() bool { return !search.loading.Get() && search.errText.Get() != "" },
							Then: func(*core.Scope) core.Node { return statusText(search.errText.Get, true) },
						},
						core.Show{
							When: func() bool {
								return !search.loading.Get() && search.errText.Get() == "" && len(search.hits.Get()) == 0 && (typed() || room == nil)
							},
							Then: func(cx *core.Scope) core.Node {
								return statusText(func() string {
									if typed() {
										return locales.ModalNoMatchingMessages(cx)
									}
									return locales.ModalNoMentions(cx)
								}, false)
							},
						},
					},
				},
			},
		},
	}
}
