// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// Rate-limit failed attempts without delaying successful pages or adding
// another second after a slow network failure.
func loadChatPage(rid id.RoomID, load func(context.Context, id.RoomID) error, rearm func(id.RoomID)) {
	started := time.Now()
	if err := load(context.Background(), rid); err != nil {
		time.Sleep(time.Second - time.Since(started))
		rearm(rid)
	}
}

func (a *App) jumpBackHandler() backHandler {
	return backHandler{
		higherPriority: true,
		canHandle:      func() bool { return a.chatView != nil && a.chatView.CanJumpBack() },
		handle:         func() bool { return a.chatView.JumpBack() },
	}
}

func (a *App) roomBackHandler() backHandler {
	return backHandler{
		canHandle: func() bool { return a.selectedRoom != nil && a.selectedRoom.GetUntracked() != "" },
		handle:    a.leaveChat,
	}
}

// leaveChat leaves the open room for the room list.
func (a *App) leaveChat() bool {
	if a.selectedRoom.Get() == "" {
		return false
	}
	if a.isSinglePane() {
		a.activePane.Set(paneRooms)
	}
	a.deselectRoom()
	return true
}

func (a *App) chatPane(cx *core.Scope) core.Node {
	a.registerBackHandler(cx, backPriorityJumpBack, a.jumpBackHandler())
	a.registerBackHandler(cx, backPriorityRoom, a.roomBackHandler())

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
	unread := a.chatUnreadPresentation(cx, currentRoom)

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

	chatPaneRef := new(core.Ref)
	return core.View{
		Ref: chatPaneRef,
		Style: core.Style{
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
			Direction:  core.Column,
			Background: theme.ColorView,
		},
		Children: []core.Node{
			a.chatHeaderBar(cx, currentRoom, enter),
			a.compactChatCallBar(cx, chatPaneRef),
			a.compactChatAudioBar(cx, chatPaneRef),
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
					a.chatTimeline(cx, unread, newMessagesNotify, typingText, enter),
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
							a.chatComposer(cx, a.composer, &a.chatView.columnRef, currentRoom, canSend, sendCurrent, onSent),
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

func (a *App) chatHistoryEdge(cx *core.Scope, older bool) core.Node {
	visible := a.chatView.HasEndFooter
	if older {
		visible = func() bool { return !a.chatView.IsEmpty() }
	}
	return core.Show{When: visible, Then: func(edgeCx *core.Scope) core.Node {
		loading := visible
		label := func() string { return locales.ChatLoadingNewer(cx) }
		var retry core.Node
		if older {
			failed := func() bool {
				p := a.previewFor(a.selectedRoom.Get())
				return p != nil && p.history.Get().err != nil
			}
			hasMore := a.chatView.HasMoreOlder
			loading = delayedIndicator(edgeCx, func() bool {
				if p := a.previewFor(a.selectedRoom.Get()); p != nil {
					return p.history.Get().loading
				}
				return hasMore()
			})
			label = func() string {
				if hasMore() {
					if !loading() {
						return ""
					}
					return locales.ChatLoadingEarlier(cx)
				}
				if failed() {
					return ""
				}
				return locales.ChatNoEarlier(cx)
			}
			retry = core.Show{
				When: failed,
				Then: func(cx *core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.PreviewHistoryRetryEarlier(cx) }, adwButtonRegular, func() {
						if p := a.previewFor(a.selectedRoom.Get()); p != nil {
							a.loadPreviewPage(p)
						}
					})
				},
			}
		}
		return core.View{
			Style: core.Style{
				Width: core.Pct(100), Height: core.Pt(uiPt(chatPadTop)), FlexShrink: core.NoShrink,
				Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: uiPt(8),
			},
			Children: []core.Node{
				retry,
				core.Show{When: loading, Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().TextMuted }}
				}},
				core.Text{ContentFunc: label, StyleFunc: func() core.Style {
					return core.Style{FontSize: a.chatTextPt(uiPt(12.5)), Color: theme.ColorTextMuted}
				}},
			},
		}
	}}
}

func (a *App) chatTimelineResizePolicy(cx *core.Scope) func() core.ListResizePolicy {
	var lastTarget id.EventID
	var inputOpen, openedAtBottom bool
	return func() core.ListResizePolicy {
		policy := core.ListResizePolicy{Anchor: core.ListResizeKeepEnd, Within: &a.chatView.columnRef}
		// An input surface opened at the live end can reveal it again on
		// dismissal, even if the reader has since scrolled up.
		open := cx.Env().KeyboardHeight() > 0 || a.hasOpenEmojiPanel()
		closingFromBottom := inputOpen && !open && openedAtBottom
		if open && !inputOpen {
			openedAtBottom = a.chatView.IsFollowingBottom()
		}
		inputOpen = open

		// Keep the row through the layout that removes its banner. A row
		// that needed no shift on opening needs no shift on closing either.
		event := a.chatComposerTargetEvent()
		event, lastTarget = cmp.Or(event, lastTarget), event
		if event != "" {
			model := a.chatView.modelSig.GetUntracked()
			if index := model.IndexByEventID(event); index >= 0 {
				policy.Target = &core.ListResizeTarget{Index: index, Margin: uiPt(8)}
			}
		} else if closingFromBottom && !a.chatView.IsFollowingBottom() {
			policy.Anchor = core.ListResizeAuto
		}
		return policy
	}
}

func (a *App) chatTimeline(
	cx *core.Scope,
	unread func() unreadPresentation,
	newMessagesNotify func() bool,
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
	var touchDragPageY core.Points
	onSelectionMove := func(e core.MouseEvent) {
		if e.PressedButton != core.MouseButtonLeft {
			a.clearMessageSelectionPress()
		}
		if a.selection.dragging() {
			frame, _ := a.chatView.boxRef.Frame()
			a.updateSelectionEdgeScroll(cx, e.Position.Y, frame.Size.Height, e.PressedButton)
		}
	}
	return core.View{
		Ref: &a.chatView.boxRef,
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
		OnMouseMove:  onSelectionMove,
		OnMouseLeave: onSelectionMove,
		OnMouseDown:  func(e core.MouseButtonEvent) { a.backMouseButton(cx, e) },
		OnMouseUp: func(e core.MouseButtonEvent) {
			a.handleMessageRowMouseUp(e)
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
								ResizePolicy:             a.chatTimelineResizePolicy(cx),
								EstimatedSize:            uiPt(56),
								MaxCells:                 chatSpareCells,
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
										return chatRowPool{}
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
								StickyAccessory: a.chatAvatarAccessory,
								Header:          a.chatHistoryEdge(cx, true),
								Footer:          a.chatHistoryEdge(cx, false),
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
								OnViewableItemsChange: a.chatView.OnViewableItemsChange,
								OnLoadMoreAtStart:     a.chatView.OnLoadMoreAtStart,
								OnLoadMore:            a.chatView.OnLoadMoreAtEnd,
								OnScrollDragStart: func(core.ScrollEvent) {
									a.chatView.OnDragStart(a.selectedRoom.Get())
								},
								OnScrollDragEnd: func(ev core.ScrollEvent) {
									a.chatView.OnDragEnd(a.selectedRoom.Get(), ev)
								},
								OnMomentumStart: func(core.ScrollEvent) { a.chatView.OnMomentumStart() },
								OnMomentumEnd:   func(core.ScrollEvent) { a.chatView.OnMomentumEnd() },
								OnScrollEnd:     func(core.ScrollEvent) { a.chatView.OnScrollEnd() },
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
			a.chatNewMessagesPill(cx, a.chatView.IsFocused, unread, newMessagesNotify),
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
