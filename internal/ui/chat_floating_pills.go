// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/uiprof"
)

const (
	maxNewMsgAvatars  = 6
	maxMentionAvatars = 4
)

type newMsgSender struct {
	UserID     id.UserID
	Abbr       string
	AvatarMXC  id.ContentURIString
	ColorIndex int
}

func unreadMentionSenders(mentions []state.UnreadMention, limit int) []newMsgSender {
	if len(mentions) == 0 || limit <= 0 {
		return nil
	}
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]newMsgSender, 0, min(len(mentions), limit))
	for _, m := range mentions {
		if m.Sender == "" {
			continue
		}
		if _, dup := seen[m.Sender]; dup {
			continue
		}
		seen[m.Sender] = struct{}{}
		abbr := m.SenderAbbr
		if abbr == "" {
			name := m.SenderName
			if name == "" {
				name = string(m.Sender)
			}
			abbr = state.AbbrFor(name)
		}
		colorIdx := m.SenderColorIdx
		if colorIdx == 0 && m.SenderName == "" && m.SenderAbbr == "" {
			colorIdx = state.ColorIndexFor(string(m.Sender))
		}
		out = append(out, newMsgSender{
			UserID:     m.Sender,
			Abbr:       abbr,
			AvatarMXC:  m.SenderAvatarMXC,
			ColorIndex: colorIdx,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func recentUnreadSenders(msgs []*state.Message, lastReadIdx int, selfID id.UserID, limit int) []newMsgSender {
	if len(msgs) == 0 || limit <= 0 {
		return nil
	}
	start := lastReadIdx + 1
	if start < 0 {
		start = 0
	}
	if start >= len(msgs) {
		return nil
	}
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]newMsgSender, 0, limit)
	for i := len(msgs) - 1; i >= start && len(out) < limit; i-- {
		m := msgs[i]
		if m == nil || m.IsPending || m.Sender == "" || (selfID != "" && m.Sender == selfID) {
			continue
		}
		if _, dup := seen[m.Sender]; dup {
			continue
		}
		seen[m.Sender] = struct{}{}
		abbr := m.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(m.SenderName)
		}
		out = append(out, newMsgSender{
			UserID:     m.Sender,
			Abbr:       abbr,
			AvatarMXC:  m.SenderAvatarMXC,
			ColorIndex: m.SenderColorIdx,
		})
	}
	return out
}

func formatNewMessagesLabel(msgs locales.Messages, count int) string {
	return msgs.ChatNewMessages(count)
}

type unreadPresentation struct {
	count    int
	senders  []newMsgSender
	mentions []state.UnreadMention
}

func (a *App) chatUnreadPresentation(cx *core.Scope, currentRoom func() state.Room) func() unreadPresentation {
	return core.NewMemoFunc(cx, func() unreadPresentation {
		_ = currentRoom().UnreadMainMessages
		rid := a.selectedRoom.Get()
		if rid == "" {
			return unreadPresentation{}
		}
		preview := a.previewFor(rid) != nil
		return readActiveTimeline(a, func(st *state.Store) unreadPresentation {
			count, lastRead := st.UnreadCountAfterReadLocked(rid)
			out := unreadPresentation{count: count}
			if count > 0 {
				out.senders = recentUnreadSenders(st.Timelines[rid], lastRead, st.Account.UserID, maxNewMsgAvatars)
			}
			if !preview {
				out.mentions = st.UnreadMentionsLocked(rid)
			}
			return out
		})
	}, func(prev, next unreadPresentation) bool {
		return prev.count == next.count && slices.Equal(prev.senders, next.senders) && slices.Equal(prev.mentions, next.mentions)
	}).Get
}

func (a *App) jumpToNextUnreadMention(rid id.RoomID, mentions []state.UnreadMention) {
	if rid == "" || len(mentions) == 0 {
		return
	}
	targetIdx := 0
	if a.mentionCursorRoom == rid && a.mentionCursorID != "" {
		for i, m := range mentions {
			if m.EventID == a.mentionCursorID {
				targetIdx = (i + 1) % len(mentions)
				break
			}
		}
	}
	target := mentions[targetIdx]
	a.mentionCursorRoom = rid
	a.mentionCursorID = target.EventID
	a.prof.Record(uiprof.ActorUser, "user.click_mentions_pill", string(rid), map[string]any{
		"event_id":    string(target.EventID),
		"thread_root": string(target.ThreadRoot),
		"unread":      len(mentions),
	})
	if target.ThreadRoot != "" {
		a.openThread(rid, target.ThreadRoot)
		a.highlightMessage(target.EventID)
		return
	}
	a.chatView.JumpToMessageWithSource(rid, target.EventID, "", jumpSourceMention)
}

func (a *App) chatPillAvatarStack(senders func() []newMsgSender, maxAvatars int) core.Node {
	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
		},
		Children: []core.Node{
			core.Each(senders, func(s newMsgSender) id.UserID { return s.UserID }, func(itemCx *core.Scope, item func() newMsgSender, idxFn func() int) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.roles()
						idx := idxFn()
						marginLeft := core.Points(0)
						if idx > 0 {
							marginLeft = uiPt(-10)
						}
						return core.Style{
							Position:     core.Relative,
							ZIndex:       maxAvatars - idx,
							Width:        core.Pt(uiPt(23)),
							Height:       core.Pt(uiPt(23)),
							CornerRadius: uiPt(999),
							BorderWidth:  uiPt(1.5),
							BorderColor:  p.Accent,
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
							uiPt(20), uiPt(999), uiPt(10),
						),
					},
				}
			}),
		},
	}
}

func (a *App) chatNewMessagesPill(cx *core.Scope, isFocused func() bool, unread func() unreadPresentation, newMessagesNotify func() bool) core.Node {
	unreadMentions := func() []state.UnreadMention { return unread().mentions }
	showUnreadMode := func() bool { return unread().count > 0 && !a.chatView.HasJumpedToUnread() }
	hasMentions := func() bool { return len(unreadMentions()) > 0 }
	// Highlight the pill only when the room's notification rules would announce
	// its new messages, as the room list badge does.
	bottomUsesAccent := func() bool { return showUnreadMode() && !hasMentions() && newMessagesNotify() }
	pillsSuppressed := func() bool { return a.hasComposerTarget() && cx.Env().KeyboardHeight() > 0 }
	showBack := func() bool { return !pillsSuppressed() && a.chatView.CanJumpBack() }
	showMentions := func() bool { return !pillsSuppressed() && hasMentions() }
	showBottom := func() bool {
		return !pillsSuppressed() && (isFocused() || showUnreadMode() || a.chatView.IsAwayFromBottom())
	}
	return core.View{
		StyleFunc: func() core.Style {
			bottom := uiPt(12)
			if !a.isSelectedRoomReadOnly() {
				bottom = uiPt(12 + chatTypingStripHeight)
			}
			return core.Style{
				Position:       core.Absolute,
				Left:           core.Pt(0),
				Right:          core.Pt(0),
				Bottom:         core.Pt(bottom),
				ZIndex:         10,
				Direction:      core.Row,
				JustifyContent: core.JustifyCenter,
				AlignItems:     core.AlignCenter,
				Gap:            uiPt(8),
				PointerEvents:  core.PointerEventsBoxNone,
			}
		},
		Children: []core.Node{
			animatedPresence(cx, showBack, floatingPillMotion(), func(backCx *core.Scope, animated *core.AnimatedStyle) core.Node {
				backTooltip := func() string {
					return formatJumpBackTooltip(locales.For(cx), a.chatView.JumpBackTop())
				}
				return core.View{
					TestID:    "chat-jump-back-pill",
					InertFunc: func() bool { return !backCx.Present() },
					LabelFunc: backTooltip,
					Tooltip:   a.tooltipFunc(backTooltip),
					OnPress: func(core.PressEvent) {
						a.chatView.JumpBack()
					},
					Style: core.Style{
						Height:         core.Pt(uiPt(36)),
						Padding:        edgesXY(uiPt(13), 0),
						CornerRadius:   uiPt(999),
						Background:     theme.ColorPopover,
						BorderWidth:    1,
						BorderColor:    theme.ColorBorder,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            uiPt(7),
						Cursor:         core.CursorPointer,
						Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: theme.ColorShadow}},
						Hover:          &core.Style{Background: theme.ColorFill},
						Active:         &core.Style{Background: theme.ColorFillStrong},
						Transition:     motionTransitionBg(),
						Animated:       animated,
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.CornerUpLeft(),
							Style: core.Style{
								FontSize: uiPt(14),
								Color:    theme.ColorTextSecondary,
							},
						},
						core.Text{
							ContentFunc: func() string { return locales.ChatJumpBack(cx) },
							MaxLines:    1,
							Style: core.Style{
								FontSize:   uiPt(13),
								FontWeight: core.FontWeightSemibold,
								Color:      theme.ColorText,
							},
						},
					},
				}
			}),
			animatedPresence(cx, showMentions, floatingPillMotion(), func(mentionCx *core.Scope, animated *core.AnimatedStyle) core.Node {
				lastMentions := core.Untracked(mentionCx, unreadMentions)
				liveMentions := func() []state.UnreadMention {
					if mentionCx.Present() {
						if cur := unreadMentions(); len(cur) > 0 {
							lastMentions = cur
						}
					}
					return lastMentions
				}
				liveMentionSenders := func() []newMsgSender {
					return unreadMentionSenders(liveMentions(), maxMentionAvatars)
				}
				liveShowMentionCount := func() bool {
					ms := liveMentions()
					return len(ms) > 0 && len(ms) > len(unreadMentionSenders(ms, maxMentionAvatars))
				}
				mentionTooltip := func() string {
					return locales.ChatJumpToMention(cx, len(liveMentions()))
				}
				return core.View{
					TestID:    "chat-mentions-pill",
					InertFunc: func() bool { return !mentionCx.Present() },
					LabelFunc: mentionTooltip,
					Tooltip:   a.tooltipFunc(mentionTooltip),
					OnPress: func(core.PressEvent) {
						if rid := a.selectedRoom.Get(); rid != "" {
							a.jumpToNextUnreadMention(rid, unreadMentions())
						}
					},
					Style: core.Style{
						Height:         core.Pt(uiPt(36)),
						Padding:        edgesXY(uiPt(13), 0),
						CornerRadius:   uiPt(999),
						Background:     theme.ColorAccent,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            uiPt(7),
						Cursor:         core.CursorPointer,
						Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: theme.ColorShadow}},
						Hover:          &core.Style{Background: theme.ColorAccentHover},
						Active:         &core.Style{Background: theme.ColorAccentPressed},
						Transition:     motionTransitionBg(),
						Animated:       animated,
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.AtSign(),
							Style: core.Style{
								FontSize: uiPt(14),
								Color:    theme.ColorOnAccent,
							},
						},
						core.Show{
							When: func() bool { return len(liveMentionSenders()) > 0 },
							Then: func(*core.Scope) core.Node {
								return a.chatPillAvatarStack(liveMentionSenders, maxMentionAvatars)
							},
						},
						core.Show{
							When: liveShowMentionCount,
							Then: func(*core.Scope) core.Node {
								return core.Text{
									TestID:      "chat-mentions-pill-count",
									ContentFunc: func() string { return strconv.Itoa(len(liveMentions())) },
									MaxLines:    1,
									Style: core.Style{
										FontSize:   uiPt(13),
										FontWeight: core.FontWeightBold,
										Color:      theme.ColorOnAccent,
									},
								}
							},
						},
					},
				}
			}),
			animatedPresence(cx, showBottom, floatingPillMotion(), func(bottomCx *core.Scope, animated *core.AnimatedStyle) core.Node {
				type bottomPillSnapshot struct {
					accent     bool
					unreadMode bool
					isFocused  bool
					count      int
					senders    []newMsgSender
				}
				capture := func() bottomPillSnapshot {
					return bottomPillSnapshot{
						accent:     bottomUsesAccent(),
						unreadMode: showUnreadMode(),
						isFocused:  isFocused(),
						count:      unread().count,
						senders:    unread().senders,
					}
				}
				last := core.Untracked(bottomCx, capture)
				snap := func() bottomPillSnapshot {
					if bottomCx.Present() && showBottom() {
						last = capture()
					}
					return last
				}
				bottomLabel := func() string {
					s := snap()
					if s.unreadMode {
						return locales.ChatJumpToUnread(cx)
					}
					if s.isFocused {
						return locales.ChatJumpToLatest(cx)
					}
					return locales.ChatGoToBottom(cx)
				}
				return core.View{
					TestID:    "chat-new-messages-pill",
					InertFunc: func() bool { return !bottomCx.Present() },
					LabelFunc: bottomLabel,
					Tooltip:   a.tooltipFunc(bottomLabel),
					OnPress: func(core.PressEvent) {
						if rid := a.selectedRoom.Get(); rid != "" {
							a.prof.Record(uiprof.ActorUser, "user.click_new_messages_pill", string(rid), map[string]any{
								"unread": unread().count,
							})
							if showUnreadMode() {
								a.chatView.JumpToFirstUnread(cx, rid, true)
							} else {
								a.chatView.ScrollToBottomAndMarkRead(cx, rid, true)
							}
						}
					},
					StyleFunc: func() core.Style {
						p := a.roles()
						s := snap()
						bg := p.Popover
						bw := core.Points(1)
						bc := p.Border
						hover := &core.Style{Background: p.Fill}
						active := &core.Style{Background: p.FillStrong}
						if s.accent {
							bg = p.Accent
							bw = 0
							bc = core.Transparent
							hover = &core.Style{Background: p.AccentHover}
							active = &core.Style{Background: p.AccentPressed}
						}
						return core.Style{
							Height:         core.Pt(uiPt(36)),
							Padding:        edgesXY(uiPt(13), 0),
							CornerRadius:   uiPt(999),
							Background:     bg,
							BorderWidth:    bw,
							BorderColor:    bc,
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            uiPt(8),
							Cursor:         core.CursorPointer,
							Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
							Hover:          hover,
							Active:         active,
							Transition:     motionTransitionFloatingPill(),
							Animated:       animated,
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.ArrowDown(),
							StyleFunc: func() core.Style {
								p := a.roles()
								c := p.TextSecondary
								if snap().accent {
									c = p.OnAccent
								}
								return core.Style{
									FontSize: uiPt(14),
									Color:    c,
								}
							},
						},
						// Half-overlapped avatars of up to 6 recent active users (only when unread > 0 and no @ pill)
						core.Show{
							When: func() bool { s := snap(); return s.accent && len(s.senders) > 0 },
							Then: func(*core.Scope) core.Node {
								return core.View{
									TestID: "chat-new-messages-avatars",
									Children: []core.Node{
										a.chatPillAvatarStack(func() []newMsgSender { return snap().senders }, maxNewMsgAvatars),
									},
								}
							},
						},
						core.Text{
							ContentFunc: func() string {
								s := snap()
								if s.unreadMode {
									return formatNewMessagesLabel(locales.For(cx), s.count)
								}
								if s.isFocused {
									return locales.ChatJumpToLatest(cx)
								}
								return locales.ChatGoToBottom(cx)
							},
							MaxLines: 1,
							StyleFunc: func() core.Style {
								p := a.roles()
								if snap().accent {
									return core.Style{
										FontSize:   uiPt(13),
										FontWeight: core.FontWeightBold,
										Color:      p.OnAccent,
									}
								}
								return core.Style{
									FontSize:   uiPt(13),
									FontWeight: core.FontWeightSemibold,
									Color:      p.Text,
								}
							},
						},
					},
				}
			}),
		},
	}
}

func (a *App) chatTypingStripOverlay(cx *core.Scope, typingText func() string) core.Node {
	readOnly := core.NewMemo(cx, a.isSelectedRoomReadOnly)
	show := func() bool { return typingText() != "" && !readOnly.Get() }
	return animatedPresence(cx, show, typingStripMotion(), func(stripCx *core.Scope, animated *core.AnimatedStyle) core.Node {
		return a.chatTypingStrip(stripCx, animated, typingText)
	})
}

func (a *App) chatTypingStrip(cx *core.Scope, animated *core.AnimatedStyle, typingText func() string) core.Node {
	// Overlaid at the bottom of chatTimeline only while someone is typing, so
	// the reserved band stays transparent and click-through when idle with zero
	// layout shift when typing state toggles.
	lastText := core.Untracked(cx, typingText)
	shownText := func() string {
		if cx.Present() {
			if t := typingText(); t != "" {
				lastText = t
			}
		}
		return lastText
	}
	dots := make([]core.Node, 3)
	for i := range dots {
		delay := time.Duration(i) * 180 * time.Millisecond
		dots[i] = core.View{
			Style: core.Style{
				Width:        core.Pt(uiPt(4)),
				Height:       core.Pt(uiPt(4)),
				CornerRadius: uiPt(999),
				Background:   theme.ColorTextMuted,
				Animation: core.KeyframeAnimation{
					Keyframes: typingDotKeyframes,
					Duration:  1200 * time.Millisecond,
					Delay:     delay,
					FrameRate: motionPulseFPS,
					Fill:      core.FillBackwards,
				},
			},
		}
	}
	return core.View{
		TestID:    "chat-typing-strip",
		InertFunc: func() bool { return !cx.Present() },
		StyleFunc: func() core.Style {
			side := a.chatComposerSideInset() + uiPt(4)
			return core.Style{
				Position:   core.Absolute,
				Left:       core.Pt(0),
				Right:      core.Pt(0),
				Bottom:     core.Pt(0),
				Height:     core.Pt(uiPt(chatTypingStripHeight)),
				ZIndex:     9,
				Background: a.roles().View,
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(6),
				Padding:    core.Edges{Left: side, Right: side},
				Animated:   animated,
			}
		},
		Children: []core.Node{
			core.View{
				TestID: "chat-typing-dots",
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(2.5),
					FlexShrink: core.NoShrink,
				},
				Children: dots,
			},
			core.Text{
				ContentFunc: shownText,
				MaxLines:    1,
				Style: core.Style{
					FlexShrink: core.Shrink(1),
					FontSize:   uiPt(12),
					Color:      theme.ColorTextMuted,
				},
			},
		},
	}
}
