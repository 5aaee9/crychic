// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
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

// Rate-limit failed attempts without delaying successful pages or adding
// another second after a slow network failure.
func loadChatPage(rid id.RoomID, load func(context.Context, id.RoomID) error, rearm func(id.RoomID)) {
	started := time.Now()
	if err := load(context.Background(), rid); err != nil {
		time.Sleep(time.Second - time.Since(started))
		rearm(rid)
	}
}

func (a *App) chatPane(cx *core.Scope) core.Node {
	// Metadata-only changes (including unread counters) do not invalidate
	// the timeline. Filter other rooms before waking the header or pills.
	currentRoom := core.NewMemoFunc(cx, func() state.Room {
		_ = a.roomListRev.Get()
		_ = a.activeRoomTimelineRev.Get()
		rid := a.selectedRoom.Get()
		if p := a.previewFor(rid); p != nil {
			d := p.details.Get()
			return state.Room{ID: rid, Name: d.Name, Abbr: d.Abbr, ColorIndex: d.ColorIndex, AvatarMXC: d.AvatarMXC, Topic: d.Topic, TopicHTML: d.TopicHTML, IsEncrypted: d.IsEncrypted, CanonicalAlias: d.CanonicalAlias}
		}
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r := st.TimelineRoomLocked(rid); r != nil {
				out = *r
			}
		})
		return out
	}, state.SameRoomSummary).Get
	unreadMain := core.NewMemo(cx, func() int { return currentRoom().UnreadMainMessages })

	newMessagesCount := func() int {
		_ = a.activeRoomTimelineRev.Get()
		_ = unreadMain.Get()
		rid := a.selectedRoom.Get()
		if rid == "" {
			return 0
		}
		var count int
		a.store.WithRLock(func(st *state.Store) {
			count, _ = st.UnreadCountAfterReadLocked(rid)
		})
		return count
	}

	newMsgSenders := func() []newMsgSender {
		_ = a.activeRoomTimelineRev.Get()
		_ = unreadMain.Get()
		rid := a.selectedRoom.Get()
		if rid == "" {
			return nil
		}
		var out []newMsgSender
		a.store.WithRLock(func(st *state.Store) {
			count, lastReadIdx := st.UnreadCountAfterReadLocked(rid)
			if count <= 0 {
				return
			}
			out = recentUnreadSenders(st.Timelines[rid], lastReadIdx, st.Account.UserID, maxNewMsgAvatars)
		})
		return out
	}

	unreadMentions := func() []state.UnreadMention {
		_ = a.activeRoomTimelineRev.Get()
		_ = unreadMain.Get()
		rid := a.selectedRoom.Get()
		if rid == "" || a.previewFor(rid) != nil {
			return nil
		}
		var out []state.UnreadMention
		a.store.WithRLock(func(st *state.Store) {
			out = st.UnreadMentionsLocked(rid)
		})
		return out
	}

	newMessagesNotify := func() bool {
		return a.unreadBadge(currentRoom()) != unreadBadgeQuiet
	}

	a.chatView.BindSignals(cx)
	a.chatView.SetOnLoadMoreAtStart(func(rid id.RoomID) {
		if p := a.previewFor(rid); p != nil {
			h := p.history.GetUntracked()
			if h.older != "" && h.err == nil {
				a.loadPreviewPage(p)
			}
			return
		}
		if a.matrix == nil {
			return
		}
		var focused bool
		a.store.WithRLock(func(st *state.Store) {
			focused = st.FocusedTimelines[rid] != nil
		})
		load := a.matrix.PaginateOlder
		if focused {
			load = a.matrix.PaginateFocusedOlder
		}
		go loadChatPage(rid, load, a.chatView.RearmLoadMoreAtStart)
	})
	a.chatView.SetOnLoadMoreAtEnd(func(rid id.RoomID) {
		if a.matrix != nil {
			go loadChatPage(rid, a.matrix.PaginateFocusedNewer, a.chatView.RearmLoadMoreAtEnd)
		}
	})
	a.bindChatAutoFollowEffects(cx)

	typingText := func() string {
		names := a.typingNames.Get()
		switch len(names) {
		case 0:
			return ""
		case 1:
			return locales.ChatTypingOne(cx, names[0])
		case 2:
			return locales.ChatTypingTwo(cx, names[0], names[1])
		default:
			return locales.ChatTypingMany(cx)
		}
	}

	sendBlocked := core.NewMemo(cx, a.isSelectedRoomSendBlocked)
	canSend := func() bool { return a.composerCanSend(a.composer) }
	onSent := func(rid id.RoomID) { a.chatView.ScrollToBottomAndMarkRead(cx, rid, true) }
	sendCurrent := func(formatted bool) { a.sendComposer(cx, a.composer, formatted, onSent) }

	enter := a.newRoomEnterMotion(cx)

	cx.Effect(func() {
		if cx.Env().KeyboardHeight() > 0 || a.composer.emojiPanel.open.Get() {
			a.chatView.ReleaseReadingPosition()
		}
	})

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.roles().View,
			}
		},
		Children: []core.Node{
			a.chatHeaderBar(cx, currentRoom, enter),
			a.compactChatCallBar(cx),
			a.compactChatAudioBar(cx),
			a.roomCallStage(cx),
			a.callStageResizeHandle(cx),
			// Keep chat timeline and composer mounted while the call stage is
			// expanded so scroll position and draft text survive stage toggles.
			core.View{
				Ref: &a.chatView.columnRef,
				StyleFunc: func() core.Style {
					st := core.Style{
						FlexGrow:  1,
						MinHeight: core.Pt(0),
						Direction: core.Column,
					}
					if a.callStageExpandedInRoom(a.selectedRoom.Get()) {
						st.Display = core.DisplayNone
					}
					return st
				},
				Children: []core.Node{
					a.roomCallBanner(cx),
					a.serverNoticeBanner(cx),
					a.knockRequestsBanner(cx),
					a.pinnedMessageBar(cx),
					a.timelineOrderBanner(cx),
					a.chatTimeline(cx, newMessagesCount, newMessagesNotify, newMsgSenders, unreadMentions, typingText, enter),
					core.Show{
						When: a.hasSelectedMessages,
						Then: a.messageSelectionBar,
					},
					core.Show{
						When: func() bool { return !a.hasSelectedMessages() && a.isSelectedRoomLeft() },
						Then: a.leftRoomBanner,
					},
					core.Show{When: func() bool { return !a.hasSelectedMessages() && a.isSelectedRoomPreview() }, Then: a.previewRoomBanner},
					core.Show{When: func() bool { return !a.hasSelectedMessages() && sendBlocked.Get() }, Then: a.sendBlockedBanner("send-blocked-banner")},
					core.View{
						StyleFunc: func() core.Style {
							st := core.Style{FlexShrink: core.NoShrink}
							if a.hasSelectedMessages() || a.isSelectedRoomReadOnly() || sendBlocked.Get() {
								st.Display = core.DisplayNone
							}
							return st
						},
						Children: []core.Node{
							a.chatComposer(cx, a.composer, currentRoom, canSend, sendCurrent, onSent),
						},
					},
				},
			},
		},
	}
}

func (a *App) bindChatAutoFollowEffects(cx *core.Scope) {
	cx.Effect(func() {
		a.chatView.SyncFromStore(cx)
	})

	prevFocused := true
	cx.Effect(func() {
		rid := a.selectedRoom.Get()
		focused := a.chatView.isChatFocused(cx, rid)
		wasFocused := prevFocused
		prevFocused = focused
		if focused && !wasFocused && rid != "" {
			a.chatView.OnFocusRegained(cx, rid)
		}
	})
}

// pinnedMessageBar renders a Telegram-style pinned message strip directly below
// the room header bar. Clicking jumps to the displayed pinned message (and
// cycles through multiple pins); the Pin button opens the full list dialog;
// the X button hides the bar locally until a new message is pinned.
func (a *App) pinnedMessageBar(cx *core.Scope) core.Node {
	pinIdx := core.NewSignal(cx, 0)

	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cx.Untrack(func() {
			pinIdx.Set(0)
		})
	})

	visiblePins := func() []state.PinnedMessage {
		rid := a.selectedRoom.Get()
		pins, _ := a.splitRoomPins(rid)
		if len(pins) == 0 {
			return nil
		}
		if a.dismissedPins.Get(a.roomOpKey(rid)) == pins[0].EventID {
			return nil
		}
		return pins
	}

	currentPin := func() (state.PinnedMessage, int, int) {
		pins := visiblePins()
		if len(pins) == 0 {
			return state.PinnedMessage{}, 0, 0
		}
		idx := pinIdx.Get()
		if idx < 0 || idx >= len(pins) {
			idx = 0
		}
		return pins[idx], idx, len(pins)
	}

	return core.Show{
		When: func() bool { return len(visiblePins()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "pinned-message-bar",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: uiPt(16), Top: uiPt(6), Right: uiPt(10), Bottom: uiPt(6)},
						Gap:         uiPt(10),
						Background:  p.View,
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					// Left Telegram-style vertical accent indicator (segmented when multiple pins)
					core.Dynamic(func(*core.Scope) core.Node {
						_, idx, total := currentPin()
						segs := total
						if segs < 1 {
							segs = 1
						}
						if segs > 4 {
							segs = 4
						}
						activeSeg := idx % segs
						bars := make([]core.Node, 0, segs)
						for i := 0; i < segs; i++ {
							isActive := i == activeSeg
							bars = append(bars, core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									bg := p.FillStronger
									if isActive {
										bg = p.Accent
									}
									return core.Style{
										Width:        core.Pt(uiPt(3)),
										FlexGrow:     1,
										CornerRadius: uiPt(999),
										Background:   bg,
									}
								},
							})
						}
						return core.View{
							Style: core.Style{
								Width:      core.Pt(uiPt(3)),
								Height:     core.Pt(uiPt(32)),
								Gap:        uiPt(2),
								FlexShrink: core.NoShrink,
							},
							Children: bars,
						}
					}),
					// Clickable title + snippet area
					core.View{
						LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToPinned(cx) }),
						OnPress: func(core.PressEvent) {
							pm, idx, total := currentPin()
							if pm.EventID == "" {
								return
							}
							a.jumpToMessageWithSource(a.selectedRoom.Get(), pm.EventID, jumpSourcePinned)
							if total > 1 {
								pinIdx.Set((idx + 1) % total)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:     1,
								FlexShrink:   core.Shrink(1),
								MinWidth:     core.Pt(0),
								Gap:          1,
								Padding:      edgesXY(uiPt(4), uiPt(2)),
								CornerRadius: uiPt(6),
								Cursor:       core.CursorPointer,
								Hover:        &core.Style{Background: a.roles().Hover},
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									_, idx, total := currentPin()
									if total > 1 {
										return locales.ChatPinnedTitleOf(cx, strconv.Itoa(idx+1), strconv.Itoa(total))
									}
									return locales.ChatPinnedTitle(cx)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(12.5),
										FontWeight: core.FontWeightBold,
										Color:      a.roles().Text,
									}
								},
							},
							a.richPreviewTextView(
								func() (textview.Document, []state.PreviewThumb) {
									pm, _, _ := currentPin()
									msgs := locales.For(cx)
									p := a.roles()
									snippet := formatPinnedSnippet(msgs, pm)
									doc, thumbs := a.messagePreviewDoc(a.selectedRoom.Get(), pm.EventID, pm.Preview, snippet, p.Sidebar, p.TextMuted)
									if pm.SenderName != "" && snippet != "" {
										doc = prependInline(doc, textview.Text{Text: msgs.PreviewSenderColon(pm.SenderName)})
									}
									return doc, thumbs
								},
								1,
								func() core.Style {
									return core.Style{
										FontSize: uiPt(12.5),
										Color:    a.roles().TextMuted,
									}
								},
								uiPt(16),
							),
						},
					},
					// View all pinned messages button (when > 1 pinned)
					core.Show{
						When: func() bool {
							_, _, total := currentPin()
							return total > 1
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Pin, func() string { return locales.ChatAllPinned(cx) }, nil, func() {
								a.pinnedOpen.Set(true)
							})
						},
					},
					// Dismiss pinned bar locally
					core.View{
						LabelFunc: func() string { return locales.ChatHidePinned(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.ChatHidePinned(cx) }),
						OnPress: func(core.PressEvent) {
							rid := a.selectedRoom.Get()
							pins, _ := a.splitRoomPins(rid)
							if rid != "" && len(pins) > 0 {
								a.dismissedPins.Set(a.roomOpKey(rid), pins[0].EventID)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(28)),
								Height:         core.Pt(uiPt(28)),
								FlexShrink:     core.NoShrink,
								CornerRadius:   uiPt(7),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Hover:          &core.Style{Background: a.roles().Hover},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.X(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().TextMuted}
								},
							},
						},
					},
				},
			}
		},
	}
}

func (a *App) chatTimeline(
	cx *core.Scope,
	newMessagesCount func() int,
	newMessagesNotify func() bool,
	newMsgSenders func() []newMsgSender,
	unreadMentions func() []state.UnreadMention,
	typingText func() string,
	enter roomEnterMotion,
) core.Node {
	highlighter := highlight.New(cx)
	cx.OnKey("alt+left", func() { a.chatView.JumpBack() })
	cx.OnKeyWith("pageup", core.KeyOptions{Repeat: true}, func() { a.chatView.PageScroll(cx, -1) })
	cx.OnKeyWith("pagedown", core.KeyOptions{Repeat: true}, func() { a.chatView.PageScroll(cx, 1) })
	roomDelay := func(owner *core.Scope, condition func() bool) func() bool {
		return delayedIndicator(owner, func() bool { a.selectedRoom.Get(); return condition() })
	}
	showEmpty := roomDelay(cx, a.chatView.IsEmpty)
	restoring := func() bool {
		a.selectedRoom.Get()
		if !a.chatView.IsRestoredSig() && !a.chatView.IsEmpty() {
			return true
		}
		// While an empty room is still hydrating before the delayed empty
		// state shows, the timeline background is blank — show the spinner.
		return a.chatView.IsEmpty() && !showEmpty() && !a.isSelectedRoomPreview()
	}
	rowKey := func(i int) any {
		m := a.chatView.modelSig.Get()
		if m == nil || i < 0 || i >= len(m.Rows) {
			return ""
		}
		return m.Rows[i].Key
	}
	var timelineH core.Points
	var touchDragPageY core.Points
	return core.View{
		Ref:      &a.chatView.boxRef,
		OnLayout: func(b core.Bounds) { timelineH = b.Size.Height },
		Responder: &core.Responder{
			Keep: true,
			Claims: []core.TouchClaim{{
				OnMove:  true,
				Capture: true,
				Ask: func(e core.ResponderEvent) bool {
					return e.Pointer == core.PointerTouch && a.selection.dragging()
				},
			}},
			OnGrant: func(e core.ResponderEvent) {
				a.updateTouchSelectionDrag(cx, a.selectedRoom.Get(), e.PagePosition.Y, &touchDragPageY)
			},
			OnMove: func(e core.ResponderEvent) {
				a.updateTouchSelectionDrag(cx, a.selectedRoom.Get(), e.PagePosition.Y, &touchDragPageY)
			},
			OnRelease: func(core.ResponderEvent) {
				a.endSelectionDrag()
			},
			OnTerminate: func(core.ResponderEvent) {
				a.endSelectionDrag()
			},
		},
		OnMouseMove: func(e core.MouseEvent) {
			if e.PressedButton != core.MouseButtonLeft {
				a.clearMessageSelectionPress()
			}
			if a.selection.dragging() {
				a.updateSelectionEdgeScroll(cx, e.Position.Y, timelineH, e.PressedButton)
			}
		},
		OnMouseDown: func(e core.MouseButtonEvent) { a.backMouseButton(cx, e) },
		OnMouseUp: func(e core.MouseButtonEvent) {
			a.handleMessageRowMouseUp(e)
		},
		OnMouseLeave: func(e core.MouseEvent) {
			if e.PressedButton != core.MouseButtonLeft {
				a.clearMessageSelectionPress()
			}
			if a.selection.dragging() {
				a.updateSelectionEdgeScroll(cx, e.Position.Y, timelineH, e.PressedButton)
			}
		},
		Style: core.Style{
			FlexGrow:   1,
			FlexShrink: core.Shrink(1),
			FlexBasis:  core.Pt(0),
			MinHeight:  core.Pt(0),
			Position:   core.Relative,
			// Clips the timeline while it rises into place on room switch.
			Overflow: core.Hidden,
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FlexBasis:  core.Pt(0),
						MinHeight:  core.Pt(0),
						Direction:  core.Column,
						FontFamily: a.effectiveChatFontFamily(),
						Animated:   enter.timelineStyle(),
					}
				},
				Children: []core.Node{
					core.View{
						StyleFunc: func() core.Style {
							st := core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								FlexBasis:  core.Pt(0),
								MinHeight:  core.Pt(0),
								Direction:  core.Column,
							}
							if !a.chatView.IsRestoredSig() {
								st.Opacity = core.Alpha(0)
							}
							return st
						},
						Children: []core.Node{
							core.List{
								TestID:    "chat-timeline-scroll",
								Behavior:  timelineScrollBehavior(cx),
								Ref:       &a.chatView.ref,
								Alignment: core.ListAlignEnd,
								MaintainVisibleContentPosition: &core.VisibleContentPosition{
									AutoscrollToBottomThreshold: chatAtBottomThreshold,
								},
								AnimateFollowEnd:         true,
								FollowEnd:                func() bool { return a.chatView.ShouldFollowEnd() && !a.hasComposerTarget() },
								EstimatedSize:            uiPt(56),
								MaxCells:                 48,
								LoadMoreAtStartThreshold: float32(chatLoadMoreScreens),
								LoadMoreThreshold:        float32(chatLoadMoreScreens),
								Style: core.Style{
									FlexGrow:   1,
									FlexShrink: core.Shrink(1),
									FlexBasis:  core.Pt(0),
									MinHeight:  core.Pt(0),
									Padding:    core.Edges{Bottom: uiPt(chatPadBottom)},
									Animated:   a.chatView.rowsAnimatedStyle(),
								},
								Count: func() int {
									if a.chatView.modelSig == nil {
										return 0
									}
									return a.chatView.modelSig.Get().Len()
								},
								Key: rowKey,
								RowType: func(i int) any {
									m := a.chatView.modelSig.Get()
									if m == nil || i < 0 || i >= len(m.Rows) {
										return chatRowPoolHead
									}
									return chatRowPoolType(m.Rows[i])
								},
								Row: func(_ *core.Scope, r core.ListRow) core.Node {
									return a.catchBoundary("chat row", func() any { return rowKey(r.Index()) }, func(rowCx *core.Scope) core.Node {
										return a.chatListCell(rowCx, r, highlighter)
									})
								},
								StickySpans: func() []core.ListSpan {
									if a.chatView.modelSig == nil {
										return nil
									}
									if m := a.chatView.modelSig.Get(); m != nil {
										return m.AvatarSpans
									}
									return nil
								},
								StickyAccessory: func(accCx *core.Scope, r core.ListRow) core.Node {
									return a.chatAvatarAccessory(accCx, r)
								},
								Header: core.Show{
									When: func() bool { return !a.chatView.IsEmpty() },
									Then: func(hdrCx *core.Scope) core.Node {
										failed := func() bool { p := a.previewFor(a.selectedRoom.Get()); return p != nil && p.history.Get().err != nil }
										hasMore := a.chatView.HasMoreOlder
										showLoading := roomDelay(hdrCx, func() bool {
											if p := a.previewFor(a.selectedRoom.Get()); p != nil {
												return p.history.Get().loading
											}
											return hasMore()
										})
										return core.View{
											Style: core.Style{
												Width:          core.Pct(100),
												Height:         core.Pt(uiPt(chatPadTop)),
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Gap:            uiPt(8),
												FlexShrink:     core.NoShrink,
											},
											Children: []core.Node{
												core.Show{
													When: failed,
													Then: func(cx *core.Scope) core.Node {
														return a.adwCompactButton(cx, func() string { return locales.PreviewHistoryRetryEarlier(cx) }, adwButtonRegular, func() {
															if p := a.previewFor(a.selectedRoom.Get()); p != nil {
																a.loadPreviewPage(p)
															}
														})
													},
												},
												core.Show{
													When: showLoading,
													Then: func(*core.Scope) core.Node {
														return nsui.Spinner{
															Size:      uiPt(14),
															LineWidth: uiPt(1.8),
															Tint:      func() core.Color { return a.roles().TextMuted },
														}
													},
												},
												core.Text{
													ContentFunc: func() string {
														if hasMore() {
															if !showLoading() {
																return ""
															}
															return locales.ChatLoadingEarlier(cx)
														}
														if failed() {
															return ""
														}
														return locales.ChatNoEarlier(cx)
													},
													StyleFunc: func() core.Style {
														return core.Style{
															FontSize: a.chatTextPt(uiPt(12.5)),
															Color:    a.roles().TextMuted,
														}
													},
												},
											},
										}
									},
								},
								Footer: core.Show{
									When: a.chatView.HasEndFooter,
									Then: func(ftrCx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{
												Width:          core.Pct(100),
												Height:         core.Pt(uiPt(chatPadTop)),
												Direction:      core.Row,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												Gap:            uiPt(8),
											},
											Children: []core.Node{
												nsui.Spinner{
													Size:      uiPt(14),
													LineWidth: uiPt(1.8),
													Tint:      func() core.Color { return a.roles().TextMuted },
												},
												core.Text{
													ContentFunc: func() string { return locales.ChatLoadingNewer(cx) },
													StyleFunc: func() core.Style {
														return core.Style{
															FontSize: a.chatTextPt(uiPt(12.5)),
															Color:    a.roles().TextMuted,
														}
													},
												},
											},
										}
									},
								},
								Empty: core.Show{
									When: func() bool { return !a.isSelectedRoomPreview() && showEmpty() },
									Then: func(emptyCx *core.Scope) core.Node {
										return a.adwStatusPageFunc(emptyCx, lucide.MessageCircle, func() string { return locales.ChatNoMessagesTitle(emptyCx) }, func() string { return locales.ChatNoMessagesDesc(emptyCx) })
									},
								},
								OnLayout: func(b core.Bounds) {
									a.chatView.OnLayout(cx, b)
								},
								OnScroll: func(ev core.ScrollEvent) {
									a.chatView.OnScroll(cx, ev)
								},
								OnViewableItemsChange: func(vi core.ViewableItems) {
									a.chatView.OnViewableItemsChange(vi)
								},
								OnLoadMoreAtStart: func() {
									a.chatView.OnLoadMoreAtStart()
								},
								OnLoadMore: func() {
									a.chatView.OnLoadMoreAtEnd()
								},
								OnScrollDragStart: func(core.ScrollEvent) {
									a.chatView.OnDragStart(a.selectedRoom.Get())
								},
								OnScrollDragEnd: func(ev core.ScrollEvent) {
									a.chatView.OnDragEnd(a.selectedRoom.Get(), ev)
								},
								OnMomentumStart: func(core.ScrollEvent) {
									a.chatView.OnMomentumStart()
								},
								OnMomentumEnd: func(core.ScrollEvent) {
									a.chatView.OnMomentumEnd()
								},
								OnScrollEnd: func(core.ScrollEvent) {
									a.chatView.OnScrollEnd()
								},
							},
						},
					},
				},
			},
			a.chatJumpGhostOverlay(cx, highlighter),
			a.floatingLoadingOverlay(cx, loadingOverlaySpec{
				When:      restoring,
				Label:     func() string { return locales.ChatJumpingToDate(cx) },
				TestID:    "chat-restore-loading",
				Immediate: true,
			}),
			a.floatingLoadingOverlay(cx, loadingOverlaySpec{
				When:     a.chatView.IsJumpLoading,
				Label:    func() string { return jumpLoadingLabel(cx, a.chatView.JumpLoadingSource()) },
				OnCancel: func() { a.chatView.CancelJump() },
				TestID:   "chat-jump-loading",
			}),
			core.Show{When: func() bool { return a.isSelectedRoomPreview() && a.chatView.IsEmpty() }, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Position: core.Absolute, Left: core.Pt(0), Right: core.Pt(0), Top: core.Pt(0), Bottom: core.Pt(0)}, Children: []core.Node{a.previewTimelineStatus(cx)}}
			}},
			a.chatTypingStripOverlay(cx, typingText),
			a.chatDayPillView(cx),
			a.chatNewMessagesPill(cx, a.chatView.IsFocused, newMessagesCount, newMessagesNotify, newMsgSenders, unreadMentions),
		},
	}
}

type chatRowPoolKind uint8

const (
	chatRowPoolHead chatRowPoolKind = iota
	chatRowPoolCompact
	chatRowPoolStatus
	chatRowPoolStatusGroup
	chatRowPoolIgnored
	chatRowPoolUnreadDivider
	chatRowPoolDayDivider
)

func chatRowPoolType(r chatRow) chatRowPoolKind {
	switch r.Kind {
	case chatRowMessage:
		if r.Compact {
			return chatRowPoolCompact
		}
		return chatRowPoolHead
	case chatRowStatus:
		return chatRowPoolStatus
	case chatRowStatusGroup:
		return chatRowPoolStatusGroup
	case chatRowIgnored:
		return chatRowPoolIgnored
	case chatRowUnreadDivider:
		return chatRowPoolUnreadDivider
	case chatRowDayDivider:
		return chatRowPoolDayDivider
	default:
		return chatRowPoolHead
	}
}

// chatListCell renders one flat recycled core.List cell pooled by chatRowPoolKind.
func (a *App) chatListCell(cx *core.Scope, r core.ListRow, highlighter textview.Highlighter) core.Node {
	snapMemo := core.NewMemoFunc(cx, func() chatRowSnapshot {
		if a.chatView.modelSig == nil {
			return chatRowSnapshot{}
		}
		m := a.chatView.modelSig.Get()
		idx := r.Index()
		if m == nil || idx < 0 || idx >= len(m.Rows) {
			return chatRowSnapshot{}
		}
		return snapshotChatRow(m.Rows[idx])
	}, chatRowSnapshotEqual)

	slot := &chatRowSlot{viewportW: a.chatView.viewportWidth, memo: snapMemo}
	kind, _ := r.Type().(chatRowPoolKind)
	if kind != chatRowPoolHead && kind != chatRowPoolCompact {
		return a.messageRow(cx, slot, highlighter, nil)
	}

	rowRef := new(core.Ref)
	var (
		hasBodyY     bool
		lastBodyY    core.Points
		lastHasReply bool
	)
	cx.Effect(func() {
		snap := snapMemo.Get()
		msg := snap.Msg
		var evID id.EventID
		if msg != nil {
			evID = msg.EventID
		}
		if hasBodyY && !snap.Compact && snap.Key != "" && lastHasReply == (msg != nil && msg.ReplyTo != nil) {
			a.chatView.setHeadBodyY(snap.Key, lastBodyY)
		}
		if evID != "" {
			a.chatView.registerRowRef(evID, rowRef)
			cx.Cleanup(func() { a.chatView.unregisterRowRef(evID, rowRef) })
		}
	})
	return core.View{
		Ref: rowRef,
		Style: core.Style{
			Width:      core.Pct(100),
			FlexShrink: core.NoShrink,
		},
		Children: []core.Node{
			a.messageRow(cx, slot, highlighter, func(y core.Points) {
				snap := snapMemo.GetUntracked()
				if !snap.Compact && snap.Key != "" {
					hasBodyY = true
					lastBodyY = y
					lastHasReply = snap.Msg != nil && snap.Msg.ReplyTo != nil
					a.chatView.setHeadBodyY(snap.Key, y)
				}
			}),
		},
	}
}

// chatAvatarAccessory renders the sticky sender avatar overlay spanning a
// message group's rows via core.List.StickySpans / StickyAccessory.
func (a *App) chatAvatarAccessory(cx *core.Scope, r core.ListRow) core.Node {
	headMemo := core.NewMemo(cx, func() chatHeadSnapshot {
		if a.chatView.modelSig == nil {
			return chatHeadSnapshot{}
		}
		m := a.chatView.modelSig.Get()
		idx := r.Index()
		if m == nil || idx < 0 || idx >= len(m.Rows) {
			return chatHeadSnapshot{}
		}
		return snapshotChatHead(m.Rows[idx])
	})
	avatarTop := func() core.Points {
		marginTop, defaultPadTop := a.messageRowHeadSpacing()
		bodyY := a.chatView.headBodyY(headMemo.Get().HeadKey, defaultPadTop)
		return marginTop + bodyY + uiPt(messageAvatarMarginTop)
	}
	return a.messageGroupAvatarGutter(cx, avatarTop, a.chatTimelinePadLeft, true, headMemo.Get)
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

func (a *App) chatNewMessagesPill(cx *core.Scope, isFocused func() bool, newMessagesCount func() int, newMessagesNotify func() bool, newMsgSenders func() []newMsgSender, unreadMentions func() []state.UnreadMention) core.Node {
	showUnreadMode := func() bool { return newMessagesCount() > 0 && !a.chatView.HasJumpedToUnread() }
	hasMentions := func() bool { return len(unreadMentions()) > 0 }
	showBottomPill := func() bool { return isFocused() || showUnreadMode() || a.chatView.IsAwayFromBottom() }
	// Highlight the pill only when the room's notification rules would announce
	// its new messages, as the room list badge does.
	bottomUsesAccent := func() bool { return showUnreadMode() && !hasMentions() && newMessagesNotify() }
	pillsSuppressed := func() bool { return a.hasComposerTarget() && cx.Env().KeyboardHeight() > 0 }
	backMotion := newMountedMotion(cx, func() bool { return !pillsSuppressed() && a.chatView.CanJumpBack() }, floatingPillMountedMotion())
	mentionMotion := newMountedMotion(cx, func() bool { return !pillsSuppressed() && hasMentions() }, floatingPillMountedMotion())
	bottomMotion := newMountedMotion(cx, func() bool { return !pillsSuppressed() && showBottomPill() }, floatingPillMountedMotion())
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
			core.Show{
				When: backMotion.mounted.Get,
				Then: func(backCx *core.Scope) core.Node {
					backTooltip := func() string {
						return formatJumpBackTooltip(locales.For(cx), a.chatView.JumpBackTop())
					}
					return core.View{
						TestID:    "chat-jump-back-pill",
						LabelFunc: backTooltip,
						Tooltip:   a.tooltipFunc(backTooltip),
						OnPress: func(core.PressEvent) {
							if !backMotion.showing.GetUntracked() {
								return
							}
							a.chatView.JumpBack()
						},
						StyleFunc: func() core.Style {
							p := a.roles()
							pe := core.PointerEventsAuto
							if !backMotion.showing.Get() {
								pe = core.PointerEventsNone
							}
							return core.Style{
								Height:         core.Pt(uiPt(36)),
								Padding:        edgesXY(uiPt(13), 0),
								CornerRadius:   uiPt(999),
								Background:     p.Popover,
								BorderWidth:    1,
								BorderColor:    p.Border,
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            uiPt(7),
								Cursor:         core.CursorPointer,
								PointerEvents:  pe,
								Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
								Hover:          &core.Style{Background: p.Fill},
								Active:         &core.Style{Background: p.FillStrong},
								Transition:     motionTransitionBg(),
								Animated:       backMotion.style,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CornerUpLeft(),
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: uiPt(14),
										Color:    a.roles().TextSecondary,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.ChatJumpBack(cx) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(13),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
						},
					}
				},
			},
			core.Show{
				When: mentionMotion.mounted.Get,
				Then: func(mentionCx *core.Scope) core.Node {
					lastMentions := core.Untracked(mentionCx, unreadMentions)
					liveMentions := func() []state.UnreadMention {
						if mentionMotion.showing.Get() {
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
						LabelFunc: mentionTooltip,
						Tooltip:   a.tooltipFunc(mentionTooltip),
						OnPress: func(core.PressEvent) {
							if !mentionMotion.showing.GetUntracked() {
								return
							}
							if rid := a.selectedRoom.Get(); rid != "" {
								a.jumpToNextUnreadMention(rid, unreadMentions())
							}
						},
						StyleFunc: func() core.Style {
							p := a.roles()
							pe := core.PointerEventsAuto
							if !mentionMotion.showing.Get() {
								pe = core.PointerEventsNone
							}
							return core.Style{
								Height:         core.Pt(uiPt(36)),
								Padding:        edgesXY(uiPt(13), 0),
								CornerRadius:   uiPt(999),
								Background:     p.Accent,
								Direction:      core.Row,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Gap:            uiPt(7),
								Cursor:         core.CursorPointer,
								PointerEvents:  pe,
								Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
								Hover:          &core.Style{Background: p.AccentHover},
								Active:         &core.Style{Background: p.AccentPressed},
								Transition:     motionTransitionBg(),
								Animated:       mentionMotion.style,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.AtSign(),
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: uiPt(14),
										Color:    a.roles().OnAccent,
									}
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
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   uiPt(13),
												FontWeight: core.FontWeightBold,
												Color:      a.roles().OnAccent,
											}
										},
									}
								},
							},
						},
					}
				},
			},
			core.Show{
				When: bottomMotion.mounted.Get,
				Then: func(bottomCx *core.Scope) core.Node {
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
							count:      newMessagesCount(),
							senders:    newMsgSenders(),
						}
					}
					last := core.Untracked(bottomCx, capture)
					snap := func() bottomPillSnapshot {
						if bottomMotion.showing.Get() && showBottomPill() {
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
						LabelFunc: bottomLabel,
						Tooltip:   a.tooltipFunc(bottomLabel),
						OnPress: func(core.PressEvent) {
							if !bottomMotion.showing.GetUntracked() {
								return
							}
							if rid := a.selectedRoom.Get(); rid != "" {
								a.prof.Record(uiprof.ActorUser, "user.click_new_messages_pill", string(rid), map[string]any{
									"unread": newMessagesCount(),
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
							pe := core.PointerEventsAuto
							if !bottomMotion.showing.Get() {
								pe = core.PointerEventsNone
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
								PointerEvents:  pe,
								Shadows:        []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
								Hover:          hover,
								Active:         active,
								Transition:     motionTransitionFloatingPill(),
								Animated:       bottomMotion.style,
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
				},
			},
		},
	}
}

func (a *App) chatTypingStripOverlay(cx *core.Scope, typingText func() string) core.Node {
	readOnly := core.NewMemo(cx, a.isSelectedRoomReadOnly)
	motion := newMountedMotion(cx, func() bool { return typingText() != "" && !readOnly.Get() }, typingStripMountedMotion())
	return core.Show{
		When: motion.mounted.Get,
		Then: func(stripCx *core.Scope) core.Node {
			return a.chatTypingStrip(stripCx, motion, typingText)
		},
	}
}

func (a *App) chatTypingStrip(cx *core.Scope, motion mountedMotion, typingText func() string) core.Node {
	// Overlaid at the bottom of chatTimeline only while someone is typing, so
	// the reserved band stays transparent and click-through when idle with zero
	// layout shift when typing state toggles.
	lastText := core.Untracked(cx, typingText)
	shownText := func() string {
		if motion.showing.Get() {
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
			StyleFunc: func() core.Style {
				return core.Style{
					Width:        core.Pt(uiPt(4)),
					Height:       core.Pt(uiPt(4)),
					CornerRadius: uiPt(999),
					Background:   a.roles().TextMuted,
					Animation: core.KeyframeAnimation{
						Keyframes: typingDotKeyframes,
						Duration:  1200 * time.Millisecond,
						Delay:     delay,
						FrameRate: motionPulseFPS,
						Fill:      core.FillBackwards,
					},
				}
			},
		}
	}
	return core.View{
		TestID: "chat-typing-strip",
		StyleFunc: func() core.Style {
			side := a.chatComposerSideInset() + uiPt(4)
			pe := core.PointerEventsAuto
			if !motion.showing.Get() {
				pe = core.PointerEventsNone
			}
			return core.Style{
				Position:      core.Absolute,
				Left:          core.Pt(0),
				Right:         core.Pt(0),
				Bottom:        core.Pt(0),
				Height:        core.Pt(uiPt(chatTypingStripHeight)),
				ZIndex:        9,
				Background:    a.roles().View,
				Direction:     core.Row,
				AlignItems:    core.AlignCenter,
				Gap:           uiPt(6),
				Padding:       core.Edges{Left: side, Right: side},
				PointerEvents: pe,
				Animated:      motion.style,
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
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink: core.Shrink(1),
						FontSize:   uiPt(12),
						Color:      a.roles().TextMuted,
					}
				},
			},
		},
	}
}

const (
	composerLineH = core.Points(20)
	composerPadV  = core.Points(12)
	composerMinH  = core.Points(32)
	composerMaxH  = core.Points(160)
)

// composerHeightForContent quantizes the multiline input's reported content
// height into whole-line steps so CJK/emoji/Latin fallback font-metric
// differences never cause single-line height jitter.
func composerHeightForContent(contentH core.Points) core.Points {
	return composerHeightForContentScaled(contentH, 1)
}

func composerMetrics(scale float32) (fontSize, lineH, minH, maxH core.Points) {
	lineH = scalePt(uiPt(composerLineH), scale)
	return scalePt(uiPt(14), scale), lineH, lineH + uiPt(composerPadV), scalePt(uiPt(composerMaxH), scale)
}

func composerHeightForContentScaled(contentH core.Points, scale float32) core.Points {
	_, lineH, minH, maxH := composerMetrics(scale)
	if contentH <= lineH*1.45 {
		return minH
	}
	lines := int(math.Round(float64(contentH) / float64(lineH)))
	if lines < 2 {
		lines = 2
	}
	return min(maxH, uiPt(composerPadV)+core.Points(lines)*lineH)
}

func appendComposerCustomEmoji(existing, shortcode string) string {
	token := ":" + shortcode + ":"
	if strings.HasSuffix(existing, " ") || strings.HasSuffix(existing, "\n") || strings.HasSuffix(existing, "\t") {
		return existing + token + " "
	}
	return existing + " " + token + " "
}
