// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func (a *App) messageRowReactions(cx *core.Scope, row *messageRowContent) func() []state.Reaction {
	if !row.displayOnly {
		return a.rowReactions(cx, row.message).Get
	}
	return func() []state.Reaction {
		if m := row.message(); m != nil {
			return m.Reactions
		}
		return nil
	}
}

func (a *App) messageReactionPills(row *messageRowContent, reactions func() []state.Reaction, hasReactions, showTrailingMeta func() bool, buildReactionMeta func(*core.Scope) core.Node) core.Node {
	msgAt := row.message
	return core.Show{
		When: hasReactions,
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "message-reactions-row",
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:     core.Row,
						Wrap:          core.Wrap,
						AlignItems:    core.AlignCenter,
						Gap:           uiPt(6),
						Margin:        core.Edges{Top: uiPt(5)},
						Width:         core.Pct(100),
						MinWidth:      core.Pt(0),
						MaxWidth:      core.Pct(100),
						PointerEvents: row.pointerEvents(),
					}
				},
				Children: []core.Node{
					core.Each(reactions, func(r state.Reaction) string { return r.Key }, func(cx *core.Scope, item func() state.Reaction, _ func() int) core.Node {
						return a.messageReactionPill(cx, msgAt, item, row.displayOnly)
					}),
					core.Show{
						When: showTrailingMeta,
						Then: func(tcx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									FlexGrow:       1,
									FlexShrink:     core.NoShrink,
									Direction:      core.Row,
									JustifyContent: core.JustifyEnd,
									AlignItems:     core.AlignEnd,
									Padding:        core.Edges{Left: uiPt(trailingMetaGap)},
								},
								Children: []core.Node{buildReactionMeta(tcx)},
							}
						},
					},
				},
			}
		},
	}
}

func (a *App) messageReactionPill(cx *core.Scope, msgAt func() *state.Message, item func() state.Reaction, displayOnly bool) core.Node {
	const (
		customReactionMaxEdge = 64
		reactionPillMaxWidth  = core.Points(180)
	)
	isCustom := func() bool { return isMXCReactionKey(item().Key) }
	emoji := a.trackMedia(cx, func() media.Ref {
		r := item()
		if !isMXCReactionKey(r.Key) {
			return media.Ref{}
		}
		return media.Ref{MXC: id.ContentURIString(r.Key), Use: media.Emoji, Size: customReactionMaxEdge}
	}, nil)

	reactionCount := core.Text{
		ContentFunc: func() string {
			return strconv.Itoa(item().Count)
		},
		MaxLines: 1,
		StyleFunc: func() core.Style {
			p := a.roles()
			c := p.TextSecondary
			if item().Reacted {
				c = p.Text
			}
			return core.Style{
				FlexShrink: core.NoShrink,
				FontSize:   a.chatTextPt(uiPt(12)),
				FontWeight: core.FontWeightSemibold,
				Color:      c,
			}
		},
	}

	pill := core.View{
		LabelFunc: func() string {
			r := item()
			if isMXCReactionKey(r.Key) {
				return locales.MsgCustomReactionCount(cx, strconv.Itoa(r.Count))
			}
			return locales.MsgReactionCount(cx, r.Key, strconv.Itoa(r.Count))
		},
		OnPress: func(core.PressEvent) {
			a.toggleMessageReaction(msgAt(), item().Key)
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := p.Card
			if item().Reacted {
				bg = p.Selection
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(4),
				Height:       core.Pt(reactionHeight(a.chatTextScaleFactor())),
				MinWidth:     core.Pt(0),
				MaxWidth:     core.Pt(uiPt(reactionPillMaxWidth)),
				FlexShrink:   core.Shrink(1),
				Padding:      edgesXY(uiPt(8), uiPt(2)),
				CornerRadius: uiPt(999),
				Overflow:     core.Hidden,
				Background:   bg,
				BorderWidth:  1,
				BorderColor:  p.Border,
				Hover:        &core.Style{Opacity: core.Alpha(0.88)},
				Transition:   motionTransitionBgOpacity(),
			}
		},
		Children: []core.Node{
			core.Show{
				When: isCustom,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(a.chatTextPt(uiPt(18))),
								Height:         core.Pt(a.chatTextPt(uiPt(18))),
								FlexShrink:     core.NoShrink,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							emoji.View(mediaViewSpec{
								Fit:   core.Contain,
								Style: fillBox,
								Loading: func(*core.Scope) core.Node {
									return nsui.Spinner{
										Size:      uiPt(12),
										LineWidth: uiPt(1.5),
										Tint:      func() core.Color { return a.roles().TextSubtle },
									}
								},
								Failed: a.mediaFailedIcon(uiPt(13)),
								Placeholder: func(*core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Image(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: a.chatTextPt(uiPt(13)), Color: a.roles().TextFaint}
										},
									}
								},
							}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return !isCustom() },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							return formatReactionKeyText(item().Key)
						},
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextSecondary
							if item().Reacted {
								c = p.Text
							}
							return core.Style{
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								FontSize:   a.chatTextPt(uiPt(12)),
								FontWeight: core.FontWeightSemibold,
								Color:      c,
							}
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					m := msgAt()
					return !displayOnly && m != nil && a.messageOpRunning(reactionOp(m.EventID, item().Key))
				},
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(10), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().TextSecondary }}
				},
				Else: func(*core.Scope) core.Node { return reactionCount },
			},
		},
	}
	if displayOnly {
		pill.OnPress = nil
		return pill
	}
	return a.adwReactionPillContextMenu(cx, pill, msgAt, item)
}

func (a *App) messageReadReceipts(cx *core.Scope, row *messageRowContent) core.Node {
	msgAt := row.message
	receipts := a.inlineReadReceipts(cx, msgAt)
	if row.displayOnly {
		return receipts
	}
	return a.readReceiptsPopover(cx, msgAt, receipts)
}

func (a *App) messageThreadSummary(cx *core.Scope, row *messageRowContent) core.Node {
	threadAt := func() *state.ThreadSummary { return row.snapshot().Thread }
	if row.displayOnly {
		t := threadAt()
		if t == nil {
			return nil
		}
		return core.Text{Content: threadReplyCountText(cx, t), Style: core.Style{FontSize: a.chatTextPt(uiPt(12)), Color: theme.ColorTextMuted}}
	}
	unreadAt := func() state.UnreadCounts { return row.snapshot().ThreadUnread }
	return a.threadSummaryRow(cx, threadAt, unreadAt, row.message)
}
