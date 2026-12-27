// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// threadsSupported reports whether the server can list the room's threads.
func (a *App) threadsSupported() bool {
	_ = a.rev.Get()
	return a.matrix != nil && a.matrix.SupportsThreadList()
}

// threadsDialog presents the thread list in a popup when the window is too
// narrow for the right sidebar.
func (a *App) threadsDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "threads" && !a.allowsRightPane() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "threads" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc:        func() string { return locales.ThreadsTitle(cx) },
		Width:            uiPt(460),
		Height:           uiPt(540),
		MobileFullScreen: true,
		Body:             []core.Node{a.threadsPaneBody(cx)},
	})
}

// threadsPaneBody lists the selected room's threads, newest activity first,
// with filters for unread threads and for the threads the user took part in.
func (a *App) threadsPaneBody(cx *core.Scope) core.Node {
	participated := core.NewSignal(cx, false)
	unreadOnly := core.NewSignal(cx, false)
	items := core.NewSignalFunc(cx, []matrix.ThreadListItem(nil), func(x, y []matrix.ThreadListItem) bool {
		return slices.EqualFunc(x, y, func(p, q matrix.ThreadListItem) bool {
			return p.Root == q.Root && p.Summary == q.Summary
		})
	})
	nextBatch := ""
	loading := core.NewSignal(cx, false)
	failed := core.NewSignal(cx, false)
	var gen uint64

	load := func(rid id.RoomID, mine bool, from string) {
		if a.matrix == nil || rid == "" {
			return
		}
		gen++
		myGen := gen
		loading.Set(true)
		failed.Set(false)
		svc := a.matrix
		go func() {
			page, err := svc.ListThreads(context.Background(), rid, mine, from)
			cx.Post(func() {
				if myGen != gen {
					return
				}
				loading.Set(false)
				if err != nil {
					failed.Set(true)
					return
				}
				nextBatch = page.NextBatch
				if from == "" {
					items.Set(page.Items)
				} else {
					items.Set(append(append([]matrix.ThreadListItem(nil), items.GetUntracked()...), page.Items...))
				}
			})
		}()
	}
	cx.Effect(func() {
		rid := a.selectedRoom.Get()
		mine := participated.Get()
		cx.Untrack(func() {
			items.Set(nil)
			nextBatch = ""
			load(rid, mine, "")
		})
	})
	loadMore := func() {
		if nextBatch == "" || loading.GetUntracked() {
			return
		}
		load(a.selectedRoom.GetUntracked(), participated.GetUntracked(), nextBatch)
	}
	unreadOf := func(root id.EventID) state.UnreadCounts {
		_ = a.rev.Get()
		var c state.UnreadCounts
		a.store.WithRLock(func(st *state.Store) {
			c = st.ThreadUnread[a.selectedRoom.Get()][root]
		})
		return c
	}
	shown := func() []matrix.ThreadListItem {
		all := items.Get()
		if !unreadOnly.Get() {
			return all
		}
		return slices.DeleteFunc(slices.Clone(all), func(it matrix.ThreadListItem) bool {
			return unreadOf(it.Root.EventID).Messages == 0
		})
	}
	// The server cannot filter by unread, so the unread filter pages on
	// until every locally unread thread is listed.
	cx.Effect(func() {
		if !unreadOnly.Get() || loading.Get() {
			return
		}
		_ = a.rev.Get()
		listed := make(map[id.EventID]bool)
		for _, it := range items.Get() {
			listed[it.Root.EventID] = true
		}
		missing := false
		a.store.WithRLock(func(st *state.Store) {
			for root, c := range st.ThreadUnread[a.selectedRoom.Get()] {
				if c.Messages > 0 && !listed[root] {
					missing = true
					return
				}
			}
		})
		if missing {
			cx.Untrack(loadMore)
		}
	})

	statusText := func(text func() string) core.Node {
		return core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(uiPt(16), uiPt(24))},
			Children: []core.Node{
				core.Text{
					ContentFunc: text,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(13), Color: a.roles().TextMuted}
					},
				},
			},
		}
	}

	return core.View{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(8), Padding: edgesXY(uiPt(12), uiPt(8)), FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							a.adwToggleGroup(cx,
								adwToggleOption{
									LabelFunc: func() string { return locales.ThreadsFilterAll(cx) },
									Active:    func() bool { return !participated.Get() && !unreadOnly.Get() },
									OnPress:   func() { participated.Set(false); unreadOnly.Set(false) },
								},
								adwToggleOption{
									LabelFunc: func() string { return locales.ThreadsFilterUnread(cx) },
									Active:    unreadOnly.Get,
									OnPress:   func() { participated.Set(false); unreadOnly.Set(true) },
								},
								adwToggleOption{
									LabelFunc: func() string { return locales.ThreadsFilterMine(cx) },
									Active:    participated.Get,
									OnPress:   func() { participated.Set(true); unreadOnly.Set(false) },
								},
							),
						},
					},
					a.adwIconButtonFunc(cx, lucide.CheckCheck, func() string { return locales.ThreadsMarkAllRead(cx) }, nil, func() {
						if a.matrix == nil {
							return
						}
						rid := a.selectedRoom.GetUntracked()
						go a.matrix.MarkThreadsRead(context.Background(), rid)
					}),
				},
			},
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				OnScroll: func(ev core.ScrollEvent) {
					if ev.ContentSize.Height-ev.Offset.Y-ev.Size.Height < uiPt(200) {
						loadMore()
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: edgesXY(uiPt(8), uiPt(4)), Gap: uiPt(2)},
						Children: []core.Node{
							core.Each(shown, func(it matrix.ThreadListItem) string { return string(it.Root.EventID) },
								func(icx *core.Scope, item func() matrix.ThreadListItem, _ func() int) core.Node {
									return a.threadListRow(icx, item, func() state.UnreadCounts { return unreadOf(item().Root.EventID) })
								}),
							core.Show{
								When: loading.Get,
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(0, uiPt(12))},
										Children: []core.Node{
											nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return failed.Get() && !loading.Get() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{AlignItems: core.AlignCenter, Gap: uiPt(8), Padding: edgesXY(uiPt(16), uiPt(24))},
										Children: []core.Node{
											statusText(func() string { return locales.ThreadsLoadFailed(cx) }),
											a.adwPillButton(cx, func() string { return locales.ThreadsRetry(cx) }, adwButtonRegular, func() {
												load(a.selectedRoom.GetUntracked(), participated.GetUntracked(), nextBatch)
											}),
										},
									}
								},
							},
							core.Show{
								When: func() bool { return !loading.Get() && !failed.Get() && len(shown()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return statusText(func() string {
										switch {
										case participated.Get():
											return locales.ThreadsEmptyMine(cx)
										case unreadOnly.Get():
											return locales.ThreadsEmptyUnread(cx)
										}
										return locales.ThreadsEmpty(cx)
									})
								},
							},
						},
					},
				},
			},
		},
	}
}

// threadListRow shows a thread root and its latest reply, and opens the
// thread when pressed.
func (a *App) threadListRow(cx *core.Scope, item func() matrix.ThreadListItem, unreadAt func() state.UnreadCounts) core.Node {
	root := func() *state.Message { return item().Root }
	latest := func() state.ReplyRef { return item().Summary.Latest }
	rootText := func() string {
		m := root()
		_, text := formatMessagePreview(locales.For(cx), matrix.BuildMessagePreview(m, a.selfUserID(), false))
		return text
	}
	return core.View{
		LabelFunc: rootText,
		OnPress: func(core.PressEvent) {
			m := root()
			if a.rightPopup.GetUntracked() == "threads" {
				a.closeMobilePopupInstant(func() { a.rightPopup.Set("") })
			}
			a.openThread(m.RoomID, m.EventID)
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Direction:    core.Row,
				Gap:          uiPt(10),
				Padding:      edgesXY(uiPt(8), uiPt(8)),
				CornerRadius: uiPt(8),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: p.Hover},
			}
		},
		Children: []core.Node{
			a.adwAvatar(cx,
				func() id.ContentURIString { return root().SenderAvatarMXC },
				func() string { return root().SenderAbbr },
				func() int { return root().SenderColorIdx },
				uiPt(32), uiPt(999), uiPt(13)),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(3)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return root().SenderName },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(13), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
								},
							},
							core.Text{
								ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().Summary.LatestAt) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(11.5), Color: a.roles().TextMuted}
								},
							},
						},
					},
					a.richPreviewTextView(
						func() (textview.Document, []state.PreviewThumb) {
							msgs := locales.For(cx)
							p := a.roles()
							rt := root()
							prev := matrix.BuildMessagePreview(rt, a.selfUserID(), false)
							_, text := formatMessagePreview(msgs, prev)
							return a.messagePreviewDoc(rt.RoomID, rt.EventID, prev, text, p.Sidebar, p.TextSecondary)
						},
						2,
						func() core.Style {
							return core.Style{FontSize: uiPt(13), Color: a.roles().TextSecondary}
						},
						uiPt(16),
					),
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), Margin: core.Edges{Top: uiPt(2)}},
						Children: []core.Node{
							core.Show{
								When: func() bool { return unreadAt().Messages > 0 },
								Then: func(*core.Scope) core.Node { return a.threadUnreadDot(unreadAt) },
							},
							core.Text{
								ContentFunc: func() string {
									sum := item().Summary
									return threadReplyCountText(cx, &sum)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, FontSize: uiPt(12), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
								},
							},
							core.Text{
								ContentFunc: func() string {
									ref := latest()
									if ref.EventID == "" {
										return ""
									}
									return formatReplySenderName(locales.For(cx), &ref)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, MaxWidth: core.Pt(uiPt(120)), FontSize: uiPt(12), Color: a.roles().TextSecondary}
								},
							},
							core.Text{
								ContentFunc: func() string {
									ref := latest()
									if ref.EventID == "" {
										return ""
									}
									return formatReplyRefSnippet(locales.For(cx), &ref)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(12), Color: a.roles().TextMuted}
								},
							},
						},
					},
				},
			},
		},
	}
}
