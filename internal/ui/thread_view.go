// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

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

	"crychic/internal/theme"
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
	cs.setDraft(a.composerDraft(composerTarget{Room: roomID, Thread: root}))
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

func (a *App) closeThread() {
	root := a.threadRoot.GetUntracked()
	if root == "" {
		return
	}
	rid := a.selectedRoom.GetUntracked()
	key := composerTarget{Room: rid, Thread: root}
	a.threadComposer.clearDraftTranslation()
	a.saveComposerDraft(key, a.threadComposer.draft.GetUntracked())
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
	return a.threadRoot != nil && a.threadRoot.Get() != "" && !a.allowsRightPane()
}

// threadPage is the open thread shown in place of the chat, with a header
// that leads back to it.
func (a *App) threadPage(cx *core.Scope, chat *core.Ref) core.Node {
	page := new(core.Ref)
	cx.OnBackPressWith(func() bool { return a.handleBack(cx) }, core.BackOptions{
		Takes: func() bool { return a.resolveBack(cx).preview == previewThread },
		Preview: func() (*core.Ref, *core.Ref, *core.Ref) {
			if cx.Env().ReduceMotion() {
				return nil, nil, nil
			}
			return page, chat, nil
		},
		Previewed: a.closeThread,
	})
	return core.View{
		Ref:    page,
		TestID: "thread-page",
		Style: core.Style{
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
			Direction:  core.Column,
			Background: theme.ColorView,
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
						BorderColor: theme.ColorHairline,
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
						Style: core.Style{
							FlexGrow:   1,
							MinWidth:   core.Pt(0),
							FontSize:   uiPt(14.5),
							FontWeight: core.FontWeightBold,
							Color:      theme.ColorText,
						},
					},
				},
			},
			a.threadPaneBody(cx),
		},
	}
}

// threadStatus is what the thread pane follows of the open thread; it is zero
// while the thread is not in the store.
type threadStatus struct {
	session, rev           uint64
	loadingOlder, hasOlder bool
}

func (a *App) openThreadStatus() threadStatus {
	rid, root := a.selectedRoom.Get(), a.threadRoot.Get()
	return readThreads(a, func(st *state.Store) threadStatus {
		tt := st.ThreadTimelines[rid]
		if tt == nil || tt.RootID != root {
			return threadStatus{}
		}
		return threadStatus{session: tt.Session, rev: tt.Rev, loadingOlder: tt.LoadingOlder, hasOlder: tt.HistoryStart != state.HistoryReached}
	})
}

// threadPaneBody lists the open thread's root and replies above its composer.
func (a *App) threadPaneBody(cx *core.Scope) core.Node {
	highlighter := highlight.New(cx)
	scrollRef := new(core.Ref)
	threadViewportW := core.NewSignal(cx, core.Points(0))
	timeline := core.NewSignal(cx, &chatTimelineModel{})
	rowAt := func(i int) chatRow {
		rows := timeline.Get().Rows
		if i < 0 || i >= len(rows) {
			return chatRow{}
		}
		return rows[i]
	}
	thread := core.NewMemo(cx, a.openThreadStatus)
	bottomThreshold := uiPt(48)
	nearBottom := core.NewSignal(cx, true)
	motion := core.NewSignal(cx, chatMotionMask(0))
	motionHeld := func() bool { return motion.Get() != 0 }
	cx.WatchScroll(func() *core.Ref { return scrollRef }, func(e core.ScrollEvent) {
		if e.Size.Width > 0 && threadViewportW.GetUntracked() != e.Size.Width {
			threadViewportW.Set(e.Size.Width)
		}
	})
	var lastSession uint64
	var lastRead id.EventID
	// markRead sends a thread receipt for the newest reply while the user is
	// at the end of the thread.
	markRead := func(rid id.RoomID, root id.EventID, msgs []*state.Message) {
		if !nearBottom.GetUntracked() || a.matrix == nil {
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
		prev := timeline.GetUntracked()
		msgs := readThreads(a, func(st *state.Store) []*state.Message {
			if tt := st.ThreadTimelines[rid]; tt != nil && tt.RootID == root {
				return snapshotMessagesLocked(tt.Messages, prev)
			}
			return nil
		})
		fresh := c.session != lastSession
		lastSession = c.session
		if fresh {
			lastRead = ""
			nearBottom.Set(true)
		}
		timeline.Set(buildChatTimelineModel(chatTimelineSource{
			RoomID: rid, ThreadRootID: root, Raw: msgs,
			IgnoredMode: c.ignored, HideDeletedMessages: c.hideDeleted,
		}))
		// Position a new thread once. The list owns subsequent end-following.
		if fresh && len(msgs) > 0 && motion.GetUntracked() == 0 {
			scrollRef.ScrollToEnd(false)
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

	onSent := func(rid id.RoomID) {
		if rid != a.selectedRoom.GetUntracked() || motion.GetUntracked() != 0 {
			return
		}
		nearBottom.Set(true)
		scrollRef.ScrollToEnd(!core.Untracked(cx, cx.Env().ReduceMotion))
	}
	sendCurrent := func(formatted bool) { a.sendComposer(cx, a.threadComposer, formatted, onSent) }
	sendBlocked := core.NewMemo(cx, a.isSelectedRoomSendBlocked)
	currentRoom := func() state.Room {
		return readRoom(a, a.selectedRoom.Get(), func(r *state.Room) state.Room { return *r })
	}

	threadColRef := new(core.Ref)
	return core.View{
		Ref:   threadColRef,
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Position: core.Relative},
				Children: []core.Node{
					core.List{
						TestID:        "thread-timeline-scroll",
						Behavior:      timelineScrollBehavior(cx),
						Ref:           scrollRef,
						EstimatedSize: uiPt(56),
						MaxCells:      chatSpareCells,
						Count:         func() int { return timeline.Get().Len() },
						Key:           func(i int) any { return rowAt(i).Key },
						RowType:       func(i int) any { return chatRowPoolType(rowAt(i)) },
						Row: func(cx *core.Scope, row core.ListRow) core.Node {
							return a.threadListCell(cx, row, rowAt, threadViewportW, highlighter)
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								FlexBasis:  core.Pt(0),
								MinHeight:  core.Pt(0),
								Padding:    core.Edges{Top: uiPt(8), Bottom: uiPt(8)},
								FontFamily: a.effectiveChatFontFamily(),
							}
						},
						Header: core.Show{
							When: func() bool { return thread.Get().loadingOlder },
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style:    core.Style{AlignItems: core.AlignCenter, Padding: edgesXY(0, uiPt(8))},
									Children: []core.Node{nsui.Spinner{Size: uiPt(16), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().TextMuted }}},
								}
							},
						},
						// Keep the bottom through font and media remeasurement only while reading the end.
						MaintainVisibleContentPosition: &core.VisibleContentPosition{AutoscrollToBottomThreshold: bottomThreshold},
						AnimateFollowEnd:               true,
						FollowEnd:                      func() bool { return !motionHeld() },
						OnScrollDragStart:              func(core.ScrollEvent) { motion.Set(motion.GetUntracked() | motionDragging) },
						OnScrollDragEnd:                func(core.ScrollEvent) { motion.Set(motion.GetUntracked() &^ motionDragging) },
						OnMomentumStart:                func(core.ScrollEvent) { motion.Set(motion.GetUntracked() | motionMomentum) },
						OnMomentumEnd:                  func(core.ScrollEvent) { motion.Set(motion.GetUntracked() &^ motionMomentum) },
						OnScrollEnd:                    func(core.ScrollEvent) { motion.Set(motion.GetUntracked() &^ motionMomentum) },
						OnScroll: func(ev core.ScrollEvent) {
							nearBottom.Set(ev.ContentSize.Height-ev.Offset.Y-ev.Size.Height < bottomThreshold)
							markRead(a.selectedRoom.GetUntracked(), a.threadRoot.GetUntracked(), timeline.GetUntracked().Source.Raw)
							if ev.Offset.Y < uiPt(200) {
								loadOlder()
							}
						},
					},
					a.floatingLoadingOverlay(cx, loadingOverlaySpec{
						When: func() bool {
							return a.threadRoot.Get() != "" && thread.Get().session == 0 && timeline.Get().Len() == 0
						},
						Label:  func() string { return locales.ChatJumpingToDate(cx) },
						TestID: "thread-loading",
					}),
				},
			},
			a.chatComposer(cx, a.threadComposer, composerLayout{
				column:      threadColRef,
				motionHeld:  motionHeld,
				hidden:      sendBlocked.Get,
				replacement: core.Show{When: sendBlocked.Get, Then: a.sendBlockedBanner("thread-send-blocked-banner")},
			}, currentRoom, func() bool { return a.composerCanSend(a.threadComposer) }, sendCurrent, onSent),
		},
	}
}

func (a *App) threadListCell(
	cx *core.Scope,
	row core.ListRow,
	rowAt func(int) chatRow,
	viewportW *core.Signal[core.Points],
	highlighter textview.Highlighter,
) core.Node {
	snap := core.NewMemoFunc(cx, func() chatRowSnapshot {
		return snapshotChatRow(rowAt(row.Index()))
	}, chatRowSnapshotEqual)
	slot := &chatRowSlot{memo: snap, inThread: true, viewportW: viewportW}
	if initial := slot.getUntracked(); initial.Kind != chatRowMessage || initial.Compact {
		return a.messageRow(cx, slot, highlighter, func(core.Points) {})
	}

	head := core.NewMemo(cx, func() chatHeadSnapshot { return snapshotChatHead(rowAt(row.Index())) })
	_, padTop := a.messageRowHeadSpacing()
	bodyY := core.NewSignal(cx, padTop)
	avatarTop := func() core.Points {
		marginTop, _ := a.messageRowHeadSpacing()
		return marginTop + bodyY.Get() + uiPt(messageAvatarMarginTop)
	}
	leftInset := func() core.Points {
		left, _ := chatTimelinePad(viewportW.Get())
		return left
	}
	return core.View{
		Style: core.Style{Width: core.Pct(100), FlexShrink: core.NoShrink, Position: core.Relative},
		Children: []core.Node{
			a.messageRow(cx, slot, highlighter, func(y core.Points) { bodyY.Set(y) }),
			a.messageGroupAvatarGutter(cx, avatarTop, leftInset, false, head.Get),
		},
	}
}
