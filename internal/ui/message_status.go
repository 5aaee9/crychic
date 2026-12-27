// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"crychic/internal/locales"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

type statusGroupActor struct {
	UserID     id.UserID
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

func uniqueStatusGroupActors(items []*state.Message, limit int) []statusGroupActor {
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]statusGroupActor, 0, limit)
	for _, it := range items {
		if it == nil || it.Sender == "" {
			continue
		}
		if _, ok := seen[it.Sender]; ok {
			continue
		}
		seen[it.Sender] = struct{}{}
		abbr := it.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(it.SenderName)
		}
		out = append(out, statusGroupActor{
			UserID:     it.Sender,
			AvatarMXC:  it.SenderAvatarMXC,
			Abbr:       abbr,
			ColorIndex: it.SenderColorIdx,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func callStatusIcon(kind state.StatusKind) *core.SVG {
	switch kind {
	case state.StatusCallVoiceInvite, state.StatusCallAnswered, state.StatusCallStarted:
		return lucide.Phone()
	case state.StatusCallVideoInvite:
		return lucide.Video()
	case state.StatusCallMissed:
		return lucide.PhoneMissed()
	default:
		return lucide.PhoneOff()
	}
}

type statusLineShape struct {
	hasMsg        bool
	isCall        bool
	callKind      state.StatusKind
	hasDetails    bool
	isCallStarted bool
	verifyEventID id.EventID
	hasEventID    bool
}

func (a *App) statusLineNode(cx *core.Scope, msgFn func() *state.Message, roomIDFn func() id.RoomID) core.Node {
	shapeMemo := core.NewMemo(cx, func() statusLineShape {
		m := msgFn()
		if m == nil {
			return statusLineShape{}
		}
		isCall := m.StatusKind.IsCall()
		var callKind state.StatusKind
		if isCall {
			callKind = m.StatusKind
		}
		var verifyEventID id.EventID
		if m.StatusKind == state.StatusVerificationRequest {
			verifyEventID = m.EventID
		}
		return statusLineShape{
			hasMsg:        true,
			isCall:        isCall,
			callKind:      callKind,
			hasDetails:    hasStateChangeDetails(m),
			isCallStarted: m.StatusKind == state.StatusCallStarted,
			verifyEventID: verifyEventID,
			hasEventID:    m.EventID != "",
		}
	})

	return core.Dynamic(func(dCx *core.Scope) core.Node {
		shape := shapeMemo.Get()
		if !shape.hasMsg {
			return core.View{}
		}
		actorPill := a.adwUserPill(dCx, adwUserPillOptions{
			TextScale: a.chatTextScaleFactor,
			UserID: func() id.UserID {
				if cur := msgFn(); cur != nil {
					return cur.Sender
				}
				return ""
			},
			RoomID: roomIDFn,
			FallbackName: func() string {
				if cur := msgFn(); cur != nil {
					return statusActorFallback(cur)
				}
				return ""
			},
		})
		targetPill := a.adwUserPill(dCx, adwUserPillOptions{
			TextScale: a.chatTextScaleFactor,
			UserID: func() id.UserID {
				if cur := msgFn(); cur != nil {
					return cur.StatusTarget
				}
				return ""
			},
			RoomID: roomIDFn,
			FallbackName: func() string {
				if cur := msgFn(); cur != nil {
					return statusTargetFallback(cur)
				}
				return ""
			},
		})

		tip := a.tooltipFunc(func() string {
			cur := msgFn()
			if cur == nil || cur.Timestamp.IsZero() {
				return ""
			}
			return locales.DateTimeFull(dCx, cur.Timestamp.Local())
		})

		textNode := core.Text{
			SpansFunc: func() []core.Span {
				return buildStatusSpans(locales.For(dCx), msgFn(), actorPill, targetPill)
			},
			StyleFunc: func() core.Style {
				st := core.Style{
					MaxWidth:   core.Pct(100),
					FontSize:   a.chatTextPt(uiPt(12.5)),
					LineHeight: a.chatTextPt(uiPt(20)),
					Color:      a.roles().TextMuted,
					TextAlign:  core.TextAlignCenter,
				}
				if shape.isCall {
					st.FlexShrink = core.Shrink(1)
					st.MinWidth = core.Pt(0)
				}
				return st
			},
		}

		var rowChildren []core.Node
		if shape.isCall {
			iconSVG := callStatusIcon(shape.callKind)
			rowChildren = []core.Node{
				core.View{
					Style: core.Style{
						MaxWidth:       core.Pct(100),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            uiPt(6),
					},
					Children: []core.Node{
						core.Icon{
							TestID: "status-call-icon",
							SVG:    iconSVG,
							StyleFunc: func() core.Style {
								return core.Style{
									FontSize:   uiPt(13.5),
									Color:      a.roles().TextMuted,
									FlexShrink: core.NoShrink,
								}
							},
						},
						textNode,
					},
				},
			}
		} else {
			rowChildren = []core.Node{textNode}
		}

		rowNode := core.View{
			TestID:  "status-message-row",
			Tooltip: tip,
			Style: core.Style{
				Width:          core.Pct(100),
				Padding:        core.Edges{Left: uiPt(12), Right: uiPt(12), Top: uiPt(4), Bottom: uiPt(4)},
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: rowChildren,
		}
		if shape.hasDetails {
			rowNode.Role = core.RoleButton
			rowNode.LabelFunc = func() string { return locales.StateChangeShow(dCx) }
			rowNode.OnPress = func(core.PressEvent) {
				if cur := msgFn(); cur != nil {
					a.stateChangeTarget.Set(cur)
				}
			}
			base := rowNode.Style
			rowNode.Style = core.Style{}
			rowNode.StyleFunc = func() core.Style {
				st := base
				st.Cursor = core.CursorPointer
				st.CornerRadius = uiPt(8)
				st.Hover = &core.Style{Background: a.roles().Hover}
				return st
			}
		}

		if shape.isCallStarted {
			rowNode = a.callStartedRow(dCx, rowNode, roomIDFn)
		}
		if shape.verifyEventID != "" {
			rowNode = a.verificationRequestRow(dCx, rowNode, shape.verifyEventID)
		}

		if !shape.hasEventID {
			return rowNode
		}

		return a.adwContextMenu(
			core.Style{Width: core.Pct(100)},
			nil,
			rowNode,
			a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(dCx) }, func() {
				cur := msgFn()
				if cur == nil {
					return
				}
				if txt := formatStatusPlainText(locales.For(dCx), cur); txt != "" {
					dCx.SetClipboard(txt)
					a.showToast(locales.MsgCopiedMessage(dCx))
				}
			}),
			core.Show{
				When: func() bool {
					cur := msgFn()
					if cur == nil || cur.EventID == "" {
						return false
					}
					rid := cur.RoomID
					if rid == "" {
						rid = roomIDFn()
					}
					return a.matrix.MessageLink(rid, cur.EventID, cur.Sender) != ""
				},
				Then: func(menuCx *core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
						cur := msgFn()
						if cur == nil || cur.EventID == "" {
							return
						}
						rid := cur.RoomID
						if rid == "" {
							rid = roomIDFn()
						}
						if link := a.matrix.MessageLink(rid, cur.EventID, cur.Sender); link != "" {
							menuCx.SetClipboard(link)
							a.showToast(locales.MsgCopiedMessageLink(menuCx))
						}
					})
				},
			},
			core.Show{
				When: func() bool {
					cur := msgFn()
					return a.canShowProperties() && cur != nil && cur.EventID != ""
				},
				Then: func(menuCx *core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
						cur := msgFn()
						if cur == nil || cur.EventID == "" {
							return
						}
						target := *cur
						if target.RoomID == "" {
							target.RoomID = roomIDFn()
						}
						a.openMessageProperties(&target)
					})
				},
			},
		)
	})
}

func (a *App) statusGroupRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	expanded := core.NewSignal(cx, false)
	var lastKey string
	cx.Effect(func() {
		key := snapAt().Key
		if lastKey != "" && key != lastKey {
			cx.Untrack(func() { expanded.Set(false) })
		}
		lastKey = key
	})
	groupItemsFn := func() []*state.Message {
		return snapAt().StatusItems
	}
	roomIDFn := func() id.RoomID {
		if items := groupItemsFn(); len(items) > 0 && items[0] != nil && items[0].RoomID != "" {
			return items[0].RoomID
		}
		return a.selectedRoom.Get()
	}
	actorsFn := func() []statusGroupActor {
		return uniqueStatusGroupActors(groupItemsFn(), 3)
	}
	summaryTextFn := func() string {
		return locales.MsgRoomUpdates(cx, len(groupItemsFn()))
	}
	avatarStack := func(stackCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Each(actorsFn, func(ac statusGroupActor) id.UserID { return ac.UserID }, func(itemCx *core.Scope, item func() statusGroupActor, idxFn func() int) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							marginLeft := core.Points(0)
							if idxFn() > 0 {
								marginLeft = uiPt(-4)
							}
							return core.Style{
								Width:        core.Pt(uiPt(17)),
								Height:       core.Pt(uiPt(17)),
								CornerRadius: uiPt(999),
								BorderWidth:  uiPt(1.5),
								BorderColor:  p.Fill,
								Margin:       core.Edges{Left: marginLeft},
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{
							a.adwAvatar(
								itemCx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return item().Abbr },
								func() int { return item().ColorIndex },
								uiPt(14), uiPt(999), uiPt(8.5),
							),
						},
					}
				}),
			},
		}
	}
	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Height:     core.Pt(1),
					FlexGrow:   1,
					MaxWidth:   core.Pt(uiPt(72)),
					Background: a.roles().FillStrong,
					Opacity:    core.Alpha(0.7),
				}
			},
		}
	}

	return core.View{
		TestID: "status-group-row",
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: uiPt(24), Right: uiPt(24), Top: uiPt(6), Bottom: uiPt(6)},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !expanded.Get() },
				Then: func(cCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pct(100),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            uiPt(10),
						},
						Children: []core.Node{
							hairline(),
							core.View{
								TestID:    "status-group-toggle",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgExpandRoomUpdates(cCx) },
								OnPress: func(core.PressEvent) {
									if a.chatView != nil {
										a.chatView.EnterFreeScroll()
									}
									expanded.Set(true)
								},
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          uiPt(6),
										Padding:      edgesXY(uiPt(10), uiPt(4)),
										CornerRadius: uiPt(999),
										Background:   p.Fill,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.FillStrong},
									}
								},
								Children: []core.Node{
									avatarStack(cCx),
									core.Text{
										ContentFunc: summaryTextFn,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: a.chatTextPt(uiPt(12.5)),
												Color:    a.roles().TextMuted,
											}
										},
									},
									core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   a.chatTextPt(uiPt(12)),
												Color:      a.roles().TextMuted,
												FlexShrink: core.NoShrink,
											}
										},
									},
								},
							},
							hairline(),
						},
					}
				},
				Else: func(eCx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pct(100),
								MaxWidth:     core.Pt(uiPt(560)),
								CornerRadius: uiPt(12),
								Background:   a.roles().Fill,
								Padding:      core.Edges{Left: uiPt(8), Right: uiPt(8), Top: uiPt(6), Bottom: uiPt(8)},
								Gap:          uiPt(2),
							}
						},
						Children: []core.Node{
							core.View{
								TestID:    "status-group-collapse",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgCollapseRoomUpdates(eCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(false) },
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Width:          core.Pct(100),
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(uiPt(8), uiPt(4)),
										CornerRadius:   uiPt(8),
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.Hover},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											avatarStack(eCx),
											core.Text{
												ContentFunc: summaryTextFn,
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   a.chatTextPt(uiPt(12)),
														FontWeight: core.FontWeightSemibold,
														Color:      a.roles().TextMuted,
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.MsgHide(eCx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: a.chatTextPt(uiPt(12)),
														Color:    a.roles().TextMuted,
													}
												},
											},
											core.Icon{
												SVG: lucide.ChevronUp(),
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   a.chatTextPt(uiPt(12)),
														Color:      a.roles().TextMuted,
														FlexShrink: core.NoShrink,
													}
												},
											},
										},
									},
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Height:     core.Pt(1),
										Background: a.roles().FillStrong,
										Margin:     core.Edges{Top: uiPt(2), Bottom: uiPt(4)},
										Opacity:    core.Alpha(0.7),
									}
								},
							},
							core.Each(groupItemsFn, func(it *state.Message) id.EventID { return it.EventID }, func(rowCx *core.Scope, itemFn func() *state.Message, _ func() int) core.Node {
								return a.statusLineNode(rowCx, itemFn, roomIDFn)
							}),
						},
					}
				},
			},
		},
	}
}

// unreadDividerRow marks where the room's unread messages began.
func (a *App) unreadDividerRow(cx *core.Scope) core.Node {
	rule := func() core.Node {
		return core.View{StyleFunc: func() core.Style {
			return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.roles().Accent}
		}}
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Width:      core.Pct(100),
				Height:     core.Pt(a.chatTextPt(uiPt(chatUnreadDividerHeight))),
				Padding:    edgesXY(uiPt(12), 0),
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(8),
			}
		},
		Children: []core.Node{
			rule(),
			core.Text{
				ContentFunc: func() string { return locales.ChatUnreadDivider(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: a.chatTextPt(uiPt(12)), FontWeight: core.FontWeightBold, Color: a.roles().Accent}
				},
			},
			rule(),
		},
	}
}

func (a *App) statusMessageRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	if snapAt().Kind == chatRowStatusGroup {
		return a.statusGroupRow(cx, snapAt)
	}
	msgFn := func() *state.Message {
		return snapAt().Msg
	}
	roomIDFn := func() id.RoomID {
		if cur := msgFn(); cur != nil && cur.RoomID != "" {
			return cur.RoomID
		}
		return a.selectedRoom.Get()
	}
	return core.View{
		Style: core.Style{
			Width:   core.Pct(100),
			Padding: core.Edges{Left: uiPt(12), Right: uiPt(12), Top: 1, Bottom: 1},
		},
		Children: []core.Node{
			a.statusLineNode(cx, msgFn, roomIDFn),
		},
	}
}

func (a *App) ignoredMessageRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	tip := a.tooltipFunc(func() string {
		m := snapAt().Msg
		if m == nil || m.Timestamp.IsZero() {
			return ""
		}
		return locales.DateTimeFull(cx, m.Timestamp.Local())
	})
	return core.View{
		TestID:  "ignored-message-row",
		Tooltip: tip,
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: uiPt(24), Right: uiPt(24), Top: uiPt(5), Bottom: uiPt(5)},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					MaxWidth:       core.Pct(100),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(6),
				},
				Children: []core.Node{
					core.Icon{
						SVG: lucide.EyeOff(),
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   a.chatTextPt(uiPt(13)),
								Color:      a.roles().TextSubtle,
								FlexShrink: core.NoShrink,
							}
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.MsgIgnored(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								FontSize:   a.chatTextPt(uiPt(12.5)),
								LineHeight: a.chatTextPt(uiPt(20)),
								FontStyle:  core.FontStyleItalic,
								Color:      a.roles().TextSubtle,
								TextAlign:  core.TextAlignCenter,
							}
						},
					},
				},
			},
		},
	}
}

// dayDividerRow separates days in the timeline in the unread divider's style,
// in neutral colors: solid rules around the day named as the date pill names
// it (Today, Yesterday, or the date).
func (a *App) dayDividerRow(cx *core.Scope, dayUnix func() int64) core.Node {
	rule := func() core.Node {
		return core.View{StyleFunc: func() core.Style {
			return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.roles().FillStrong}
		}}
	}
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Width:      core.Pct(100),
				Height:     core.Pt(a.chatTextPt(uiPt(chatDayDividerHeight))),
				Padding:    edgesXY(uiPt(12), 0),
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(8),
			}
		},
		Children: []core.Node{
			rule(),
			core.Text{
				ContentFunc: func() string {
					day := time.Unix(dayUnix(), 0).In(cx.WallTime().Location())
					return formatDayPill(locales.For(cx), day, cx.WallTime())
				},
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: a.chatTextPt(uiPt(12)), FontWeight: core.FontWeightBold, Color: a.roles().TextMuted}
				},
			},
			rule(),
		},
	}
}
