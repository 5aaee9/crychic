// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/base/textview/highlight"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// openThread shows the thread at root in roomID: in the right sidebar on wide
// windows, else in place of the chat.
func (a *App) openThread(roomID id.RoomID, root id.EventID) {
	if roomID == "" || root == "" || a.isReadOnlyRoom(roomID) {
		return
	}
	if a.selectedRoom.GetUntracked() != roomID {
		a.navigateRoom(roomID)
	}
	a.closeThreadNotification(roomID, root)
	if a.threadRoot.GetUntracked() == root {
		a.rightPane.Set("thread")
		return
	}
	a.closeThread()
	cs := a.threadComposer
	cs.clearDraftTranslation()
	cs.text.Set(a.composerDraft(composerTarget{Room: roomID, Thread: root}))
	cs.replyTo.Set(nil)
	cs.editing.Set(nil)
	a.threadRoot.Set(root)
	a.rightPane.Set("thread")
	if a.matrix != nil {
		svc := a.matrix
		go func() {
			if _, ignored := mxerr.IgnoredSender(svc.OpenThread(context.Background(), roomID, root)); ignored {
				a.postToRoot(func(cx *core.Scope) {
					if a.matrix == svc && a.threadRoot.Get() == root {
						a.showToast(locales.MsgIgnored(cx))
					}
				})
			}
		}()
	}
}

// hasHigherPriorityBack reports whether back has something to dismiss or pop
// before leaving the chat pane or letting Android leave the app.
func (a *App) hasHigherPriorityBack(cx *core.Scope) bool {
	if cx != nil && cx.Env().KeyboardHeight() > 0 {
		return true
	}
	if a.hasActiveModalUntracked() || a.hasPendingLoadCancel() {
		return true
	}
	if a.hasOpenEmojiPanel() || a.isUserDeckOpen() || a.hasSelectedMessagesUntracked() {
		return true
	}
	if a.callStage != nil && a.callStage.GetUntracked() == callStageExpanded && a.selectedRoom != nil && a.callStageVisible(a.selectedRoom.GetUntracked()) {
		return true
	}
	if a.threadPageOpen() {
		return true
	}
	return a.chatView != nil && a.chatView.CanJumpBack()
}

// canHandleBack reports whether the root back handler has anything to dismiss
// or pop. Returning false at the root room list lets Android run its native
// predictive back-to-home preview.
func (a *App) canHandleBack(cx *core.Scope) bool {
	if a.hasHigherPriorityBack(cx) {
		return true
	}
	if a.selectedInvite != nil && a.selectedInvite.GetUntracked() != "" {
		return true
	}
	return a.selectedRoom != nil && a.selectedRoom.GetUntracked() != ""
}

// leaveChatOrInvite closes an open invite or leaves the current room for the
// room list.
func (a *App) leaveChatOrInvite() {
	if a.selectedInvite != nil && a.selectedInvite.GetUntracked() != "" {
		a.selectedInvite.Set("")
		if a.isSinglePane() {
			a.activePane.Set(paneRooms)
		}
		return
	}
	a.leaveChat()
}

// handleBack handles back at the root and Escape forwarded by the composer.
func (a *App) handleBack(cx *core.Scope) bool {
	if cx.Env().KeyboardHeight() > 0 {
		cx.DismissKeyboard()
		return true
	}
	// core.Modal takes platform back first. For a direct call, use the same
	// dialog handler so a subpage can take back without closing its dialog.
	if a.handleActiveModalBack() || a.cancelTopPendingLoad() {
		return true
	}
	if a.closeEmojiPanels(cx) {
		return true
	}
	if a.closeUserDeck() {
		return true
	}
	if a.hasSelectedMessages() {
		a.clearMessageSelection()
		return true
	}
	if a.callStage != nil && a.callStage.GetUntracked() == callStageExpanded && a.selectedRoom != nil && a.callStageVisible(a.selectedRoom.GetUntracked()) {
		a.callStage.Set(callStageDocked)
		return true
	}
	if a.selectedInvite != nil && a.selectedInvite.GetUntracked() != "" {
		a.selectedInvite.Set("")
		if a.isSinglePane() {
			a.activePane.Set(paneRooms)
		}
		return true
	}
	return a.escapeChat()
}

// escapeChat closes a narrow-screen thread, else returns to the previous jump
// position, else leaves the open room for the room list.
func (a *App) escapeChat() bool {
	if a.threadPageOpen() {
		a.closeThread()
		return true
	}
	if a.chatView.JumpBack() {
		return true
	}
	return a.leaveChat()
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

func (a *App) closeThread() {
	root := a.threadRoot.GetUntracked()
	if root == "" {
		return
	}
	rid := a.selectedRoom.GetUntracked()
	key := composerTarget{Room: rid, Thread: root}
	a.threadComposer.clearDraftTranslation()
	a.saveComposerDraft(key, a.threadComposer.text.GetUntracked())
	a.threadRoot.Set("")
	if a.rightPane.GetUntracked() == "thread" {
		a.rightPane.Set("")
	}
	if a.matrix != nil {
		a.matrix.CloseThread(rid)
	}
}

// threadPageOpen reports whether the open thread replaces the chat, as it
// does on windows too narrow for the right sidebar.
func (a *App) threadPageOpen() bool {
	return a.threadRoot.Get() != "" && !a.allowsRightPane()
}

// threadPage is the open thread shown in place of the chat, with a header
// that leads back to it.
func (a *App) threadPage(cx *core.Scope) core.Node {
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
			core.View{
				StyleFunc: func() core.Style {
					padLeft := uiPt(headerBackInset)
					if a.verticalBar.holdsBack() {
						padLeft = uiPt(16)
					}
					return core.Style{
						Height:      core.Pt(uiPt(headerBarHeight)),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         uiPt(8),
						Padding:     core.Edges{Left: padLeft, Right: uiPt(16)},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: a.roles().Hairline,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return !a.verticalBar.holdsBack() },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx,
								func() *core.SVG { return lucide.ArrowLeft() },
								func() string { return locales.ThreadBack(cx) },
								nil,
								a.closeThread)
						},
					},
					core.Text{
						ContentFunc:           func() string { return locales.ThreadTitle(cx) },
						MaxLines:              1,
						MaxFontSizeMultiplier: chromeMaxFontScale,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   uiPt(14.5),
								FontWeight: core.FontWeightBold,
								Color:      a.roles().Text,
							}
						},
					},
				},
			},
			a.threadPaneBody(cx),
		},
	}
}

// threadGroup is one sender group of the thread view.
type threadGroup struct {
	Key       string
	RowKeys   []string
	HasAvatar bool
}

func threadGroupsEqual(a, b []threadGroup) bool {
	return slices.EqualFunc(a, b, func(x, y threadGroup) bool {
		return x.Key == y.Key && x.HasAvatar == y.HasAvatar && slices.Equal(x.RowKeys, y.RowKeys)
	})
}

// threadStatus is what the thread pane follows of the open thread; it is zero
// while the thread is not in the store.
type threadStatus struct {
	session, rev           uint64
	loadingOlder, hasOlder bool
}

func (a *App) openThreadStatus() threadStatus {
	_ = a.rev.Get()
	rid, root := a.selectedRoom.Get(), a.threadRoot.Get()
	var out threadStatus
	a.store.WithRLock(func(st *state.Store) {
		if tt := st.ThreadTimelines[rid]; tt != nil && tt.RootID == root {
			out = threadStatus{session: tt.Session, rev: tt.Rev, loadingOlder: tt.LoadingOlder, hasOlder: tt.HistoryStart != state.HistoryReached}
		}
	})
	return out
}

// threadPaneBody lists the open thread's root and replies above its composer.
func (a *App) threadPaneBody(cx *core.Scope) core.Node {
	highlighter := highlight.New(cx)
	scrollRef := new(core.Ref)
	threadViewportW := core.NewSignal(cx, core.Points(0))
	groups := core.NewSignalFunc(cx, []threadGroup(nil), threadGroupsEqual)
	thread := core.NewMemo(cx, a.openThreadStatus)
	rowSlots := make(map[string]*chatRowSlot)
	heads := make(map[string]*core.Signal[chatHeadSnapshot])
	nearBottom := true
	var dragging, followScale bool
	firstScale := true
	cx.Effect(func() {
		_ = a.chatTextScalePct()
		_ = a.chatImageScalePct()
		_ = a.uiFontFamilyName()
		_ = a.chatFontFamilyName()
		_ = a.monoFontFamilyName()
		followScale = !firstScale && nearBottom && !dragging
		firstScale = false
	})
	var viewportSize, contentSize core.Size
	cx.WatchScroll(func() *core.Ref { return scrollRef }, func(e core.ScrollEvent) {
		if e.Size == viewportSize && e.ContentSize == contentSize {
			return
		}
		viewportSize, contentSize = e.Size, e.ContentSize
		threadViewportW.Set(e.Size.Width)
		// AnchorContent preserves a reading position, not the bottom edge of a growing thread.
		if followScale {
			followScale = false
			scrollRef.ScrollToEnd(false)
		}
	})
	var lastSession uint64
	var lastRead id.EventID
	// markRead sends a thread receipt for the newest reply while the user is
	// at the end of the thread.
	markRead := func(rid id.RoomID, root id.EventID, msgs []*state.Message) {
		if !nearBottom || a.matrix == nil {
			return
		}
		for i := len(msgs) - 1; i >= 0; i-- {
			m := msgs[i]
			if m == nil || m.ThreadRoot != root || !isRealPersistableEvent(m) {
				continue
			}
			if m.EventID != lastRead {
				lastRead = m.EventID
				a.matrix.MarkThreadRead(context.Background(), rid, root, m.EventID)
			}
			return
		}
	}
	var lastMsgs []*state.Message

	type threadContent struct {
		session, rev uint64
		ignored      config.IgnoredMessageMode
		hideDeleted  bool
	}
	core.Watch(cx, func() threadContent {
		t := thread.Get()
		return threadContent{session: t.session, rev: t.rev, ignored: a.chatIgnoredMessagesMode(), hideDeleted: a.chatHidesDeletedMessages()}
	}, func(c threadContent) {
		rid, root := a.selectedRoom.GetUntracked(), a.threadRoot.GetUntracked()
		var msgs []*state.Message
		a.store.WithRLock(func(st *state.Store) {
			if tt := st.ThreadTimelines[rid]; tt != nil && tt.RootID == root {
				msgs = slices.Clone(tt.Messages)
			}
		})
		fresh := c.session != lastSession
		lastSession = c.session
		if fresh {
			clear(rowSlots)
			clear(heads)
			lastRead = ""
		}
		model := buildChatTimelineModel(chatTimelineSource{RoomID: rid, ThreadRootID: root, Raw: msgs, IgnoredMode: c.ignored, HideDeletedMessages: c.hideDeleted})
		var next []threadGroup
		for i, row := range model.Rows {
			snap := snapshotChatRow(row)
			if slot := rowSlots[row.Key]; slot != nil {
				slot.sig.Set(snap)
			} else {
				rowSlots[row.Key] = &chatRowSlot{sig: core.NewSignalFunc(cx, snap, chatRowSnapshotEqual), inThread: true, viewportW: threadViewportW}
			}
			if row.Kind == chatRowMessage && row.GroupHead >= 0 && row.GroupHead != i && len(next) > 0 {
				last := &next[len(next)-1]
				last.RowKeys = append(last.RowKeys, row.Key)
				continue
			}
			g := threadGroup{Key: row.Key, RowKeys: []string{row.Key}, HasAvatar: row.Kind == chatRowMessage}
			if g.HasAvatar {
				head := snapshotChatHead(row)
				if sig := heads[row.Key]; sig != nil {
					sig.Set(head)
				} else {
					heads[row.Key] = core.NewSignal(cx, head)
				}
			}
			next = append(next, g)
		}
		groups.Set(next)
		lastMsgs = msgs
		if fresh || nearBottom {
			cx.Post(func() { scrollRef.ScrollToEnd(false) })
		}
		markRead(rid, root, msgs)
	})

	loadOlder := func() {
		if t := thread.GetUntracked(); !t.hasOlder || t.loadingOlder || a.matrix == nil {
			return
		}
		rid := a.selectedRoom.GetUntracked()
		go a.matrix.PaginateThreadOlder(context.Background(), rid)
	}

	onSent := func(id.RoomID) {
		nearBottom = true
		scrollRef.ScrollToEnd(true)
	}
	sendCurrent := func(formatted bool) { a.sendComposer(cx, a.threadComposer, formatted, onSent) }
	sendBlocked := core.NewMemo(cx, a.isSelectedRoomSendBlocked)
	currentRoom := func() state.Room {
		_ = a.rev.Get()
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[a.selectedRoom.Get()]; ok {
				out = *r
			}
		})
		return out
	}

	threadColRef := new(core.Ref)
	return core.View{
		Ref:   threadColRef,
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative},
				Children: []core.Node{
					core.Scroll{
						TestID:        "thread-timeline-scroll",
						Behavior:      timelineScrollBehavior(cx),
						Ref:           scrollRef,
						AnchorContent: true,
						OnScrollDragStart: func(core.ScrollEvent) {
							dragging = true
							followScale = false
						},
						OnScrollDragEnd: func(core.ScrollEvent) { dragging = false },
						Style:           core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						OnScroll: func(ev core.ScrollEvent) {
							nearBottom = ev.ContentSize.Height-ev.Offset.Y-ev.Size.Height < uiPt(48)
							if !ev.Stale {
								followScale = false
							}
							markRead(a.selectedRoom.GetUntracked(), a.threadRoot.GetUntracked(), lastMsgs)
							if ev.Offset.Y < uiPt(200) {
								loadOlder()
							}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Padding:    core.Edges{Top: uiPt(8), Bottom: uiPt(8)},
										FontFamily: a.effectiveChatFontFamily(),
									}
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return thread.Get().loadingOlder },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style:    core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(0, uiPt(8))},
												Children: []core.Node{nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }}},
											}
										},
									},
									core.Each(groups.Get, func(g threadGroup) string { return g.Key },
										func(gcx *core.Scope, item func() threadGroup, _ func() int) core.Node {
											return a.threadMessageGroup(gcx, item, rowSlots, heads, highlighter)
										}),
								},
							},
						},
					},
					a.floatingLoadingOverlay(cx, loadingOverlaySpec{
						When: func() bool {
							return a.threadRoot.Get() != "" && thread.Get().session == 0 && len(groups.Get()) == 0
						},
						Label:  func() string { return locales.ChatJumpingToDate(cx) },
						TestID: "thread-loading",
					}),
				},
			},
			core.Show{When: sendBlocked.Get, Then: a.sendBlockedBanner("thread-send-blocked-banner")},
			core.View{
				StyleFunc: func() core.Style {
					st := core.Style{FlexShrink: core.NoShrink}
					if sendBlocked.Get() {
						st.Display = core.DisplayNone
					}
					return st
				},
				Children: []core.Node{
					a.chatComposer(cx, a.threadComposer, threadColRef, currentRoom, func() bool { return a.composerCanSend(a.threadComposer) }, sendCurrent, onSent),
				},
			},
		},
	}
}

func (a *App) threadMessageGroup(
	cx *core.Scope,
	item func() threadGroup,
	rowSlots map[string]*chatRowSlot,
	heads map[string]*core.Signal[chatHeadSnapshot],
	highlighter textview.Highlighter,
) core.Node {
	groupKey := item().Key
	_, initPadTop := messageRowHeadSpacing(a.chatMessageGroupGapPt())
	headBodyY := core.NewSignal(cx, initPadTop)
	avatarTop := func() core.Points {
		marginTop, _ := a.messageRowHeadSpacing()
		return marginTop + headBodyY.Get() + uiPt(messageAvatarMarginTop)
	}
	headFn := func() chatHeadSnapshot {
		if sig := heads[groupKey]; sig != nil {
			return sig.Get()
		}
		return chatHeadSnapshot{HeadKey: groupKey, Abbr: "?"}
	}
	children := []core.Node{
		core.Each(func() []string { return item().RowKeys }, func(k string) string { return k },
			func(rowCx *core.Scope, keyFn func() string, _ func() int) core.Node {
				rowKey := keyFn()
				slot := rowSlots[rowKey]
				if slot == nil {
					return nil
				}
				return a.messageRow(rowCx, slot, highlighter, func(y core.Points) {
					if rowKey != groupKey {
						return
					}
					if headBodyY.GetUntracked() != y {
						headBodyY.Set(y)
					}
				})
			}),
	}
	if item().HasAvatar {
		var leftInset func() core.Points
		if slot := rowSlots[groupKey]; slot != nil && slot.viewportW != nil {
			vw := slot.viewportW
			leftInset = func() core.Points { l, _ := chatTimelinePad(vw.Get()); return l }
		}
		children = append(children, a.messageGroupAvatarGutter(cx, avatarTop, leftInset, false, headFn))
	}
	return core.View{
		Style:    core.Style{Width: core.Pct(100), FlexShrink: core.NoShrink, Position: core.Relative},
		Children: children,
	}
}
