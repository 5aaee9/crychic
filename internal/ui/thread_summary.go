// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// threadSummaryRowHeight is the estimated height of a thread summary row,
// including its top margin.
const threadSummaryRowHeight = core.Points(37)

// threadSummaryRow shows a thread root's reply count and latest reply under
// the root message, and opens the thread when pressed.
func (a *App) threadSummaryRow(cx *core.Scope, threadAt func() *state.ThreadSummary, unreadAt func() state.UnreadCounts, msgAt func() *state.Message) core.Node {
	return core.Show{
		When: func() bool { return threadAt() != nil },
		Then: func(cx *core.Scope) core.Node {
			latest := func() state.ReplyRef {
				if t := threadAt(); t != nil {
					return t.Latest
				}
				return state.ReplyRef{}
			}
			return core.View{
				LabelFunc: func() string { return threadReplyCountText(cx, threadAt()) },
				Tooltip:   a.tooltipFunc(func() string { return locales.ThreadOpen(cx) }),
				OnPress: func(core.PressEvent) {
					if m := msgAt(); m != nil {
						a.openThread(m.RoomID, m.EventID)
					}
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						Cursor:       core.CursorPointer,
						Hover:        &core.Style{Background: p.Hover},
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          uiPt(8),
						Margin:       core.Edges{Top: uiPt(5)},
						Padding:      edgesXY(uiPt(8), uiPt(6)),
						CornerRadius: uiPt(8),
						MinWidth:     core.Pt(0),
						MaxWidth:     core.Pct(100),
						Background:   p.Fill,
					}
				},
				Children: []core.Node{
					a.adwAvatar(cx,
						func() id.ContentURIString { return latest().SenderAvatarMXC },
						func() string { return latest().SenderAbbr },
						func() int { return latest().ColorIndex },
						uiPt(20), uiPt(999), uiPt(10)),
					core.Show{
						When: func() bool { return unreadAt().Messages > 0 },
						Then: func(*core.Scope) core.Node { return a.threadUnreadDot(unreadAt) },
					},
					core.Text{
						ContentFunc: func() string { return threadReplyCountText(cx, threadAt()) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								FontSize:   a.chatTextPt(uiPt(12.5)),
								FontWeight: core.FontWeightSemibold,
								Color:      a.roles().Text,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							ref := latest()
							return formatReplySenderName(locales.For(cx), &ref)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								MaxWidth:   core.Pt(uiPt(160)),
								FontSize:   a.chatTextPt(uiPt(12.5)),
								Color:      a.roles().TextSecondary,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							ref := latest()
							return formatReplyRefSnippet(locales.For(cx), &ref)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								MinWidth: core.Pt(0),
								FontSize: a.chatTextPt(uiPt(12.5)),
								Color:    a.roles().TextMuted,
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							t := threadAt()
							if t == nil || t.LatestAt.IsZero() {
								return ""
							}
							return formatSidebarTimestamp(locales.For(cx), t.LatestAt)
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.NoShrink,
								FontSize:   a.chatTextPt(uiPt(11.5)),
								Color:      a.roles().TextMuted,
							}
						},
					},
				},
			}
		},
	}
}

// threadUnreadDot marks a thread with unread replies in the colors of the
// room list's unread badges.
func (a *App) threadUnreadDot(unreadAt func() state.UnreadCounts) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			u := unreadAt()
			c := p.TextSecondary
			switch {
			case u.Highlights > 0:
				c = p.Danger
			case u.Notifications > 0:
				c = p.Accent
			}
			return core.Style{
				Width:        core.Pt(uiPt(8)),
				Height:       core.Pt(uiPt(8)),
				FlexShrink:   core.NoShrink,
				CornerRadius: uiPt(999),
				Background:   c,
			}
		},
	}
}

// selectedRoomThreadsUnread sums the unread counts of the selected room's
// threads.
func (a *App) selectedRoomThreadsUnread() state.UnreadCounts {
	_ = a.rev.Get()
	rid := a.selectedRoom.Get()
	var sum state.UnreadCounts
	a.store.WithRLock(func(st *state.Store) {
		for _, c := range st.ThreadUnread[rid] {
			sum = sum.Add(c)
		}
	})
	return sum
}

// withThreadsUnreadDot marks button when the selected room has unread
// threads.
func (a *App) withThreadsUnreadDot(button core.Node) core.Node {
	return a.withUnreadDot(button, a.selectedRoomThreadsUnread)
}

// withUnreadDot overlays a thread unread dot on the top right corner of
// button, leaving its layout unchanged.
func (a *App) withUnreadDot(button core.Node, unreadAt func() state.UnreadCounts) core.Node {
	return core.View{Children: []core.Node{
		button,
		core.Show{
			When: func() bool { return unreadAt().Messages > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{
					Style:    core.Style{Position: core.Absolute, Top: core.Pt(uiPt(4)), Right: core.Pt(uiPt(4)), PointerEvents: core.PointerEventsNone},
					Children: []core.Node{a.threadUnreadDot(unreadAt)},
				}
			},
		},
	}}
}

func threadReplyCountText(cx *core.Scope, t *state.ThreadSummary) string {
	if t == nil {
		return ""
	}
	return locales.ThreadReplyCount(cx, t.Count)
}
