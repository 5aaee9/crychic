// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func (a *App) hasSelectedMessages() bool {
	return a.selection.active()
}

// messageContentPointerEvents keeps a message row's content (reply preview,
// sender, body, attachments) from taking the pointer in selection mode, so
// clicks and right-clicks anywhere on the row reach the selection overlay or
// the message's own context menu instead of the entity underneath.
func (a *App) messageContentPointerEvents() core.PointerEvents {
	if a.hasSelectedMessages() {
		return core.PointerEventsNone
	}
	return core.PointerEventsAuto
}

func (a *App) isMessageSelected(evID id.EventID) bool { return a.selection.contains(evID) }

func (a *App) selectedMessageCount() int { return a.selection.count() }

// holdSelectionStart keeps the row a selection starts on at the screen
// position it has, as turning selection on adds a checkbox to every row
// (rewrapping long messages) and swaps the composer for the selection bar.
func (a *App) holdSelectionStart(evID id.EventID) {
	if a.chatView == nil || a.hasSelectedMessagesUntracked() {
		return
	}
	a.chatView.HoldRowOnScreen(evID)
}

func (a *App) hasSelectedMessagesUntracked() bool { return a.selection.activeUntracked() }

func (a *App) clearMessageSelection() {
	wasActive := a.hasSelectedMessagesUntracked()
	a.selection.clear()
	if wasActive && a.chatView != nil {
		a.chatView.ReleaseHeldRow()
	}
}

func (a *App) toggleMessageSelection(evID id.EventID) {
	if evID == "" || !a.selection.started() {
		return
	}
	if !a.selection.toggle(evID) {
		a.clearMessageSelection()
	}
}

func (a *App) startMessageSelection(cx *core.Scope, evID id.EventID) {
	if evID == "" || !a.selection.started() {
		return
	}
	if cx != nil {
		cx.ClearTextSelection()
	}
	a.holdSelectionStart(evID)
	a.selection.start(evID)
}

func (a *App) isProgrammaticTimelineScroll() bool {
	return a.chatView != nil && a.chatView.IsProgrammaticScrolling()
}

// beginSelectionDrag starts a press-and-drag selection gesture in selection
// mode. Toggling an unselected message paints selection ON across dragged rows;
// toggling an already-selected message paints selection OFF. It reports whether
// the gesture started, which already toggled evID; when it did not, the press
// is left to toggle the message on its own.
func (a *App) beginSelectionDrag(roomID id.RoomID, evID id.EventID) bool {
	if evID == "" || !a.selection.started() || a.isProgrammaticTimelineScroll() {
		return false
	}
	a.selection.beginDrag(evID)
	a.applySelectionDragRange(roomID, evID)
	return true
}

func (a *App) endSelectionDrag() {
	a.selection.endDrag()
	if len(a.selection.messagesUntracked()) == 0 {
		a.clearMessageSelection()
	}
}

// updateSelectionEdgeScroll starts, adjusts, or stops smooth edge
// auto-scrolling when the user holds left-click near the top or bottom margin
// of the timeline during multi-message drag selection.
func (a *App) updateSelectionEdgeScroll(cx *core.Scope, localY, viewportH core.Points, pressed core.MouseButton) {
	if !a.selection.dragging() {
		a.selection.stopScroll()
		return
	}
	if pressed != core.MouseButtonLeft {
		a.endSelectionDrag()
		return
	}
	const (
		edgeMargin core.Points = 48
		minStep    core.Points = 4
		maxStep    core.Points = 18
	)
	var speed core.Points
	if viewportH > 0 {
		if localY < uiPt(edgeMargin) {
			ratio := min((uiPt(edgeMargin)-localY)/uiPt(edgeMargin), 1.5)
			speed = -(uiPt(minStep) + uiPt(maxStep-minStep)*ratio)
		} else if localY > viewportH-uiPt(edgeMargin) {
			ratio := min((localY-(viewportH-uiPt(edgeMargin)))/uiPt(edgeMargin), 1.5)
			speed = uiPt(minStep) + uiPt(maxStep-minStep)*ratio
		}
	}
	if speed == 0 {
		a.selection.stopScroll()
		return
	}
	gen, started := a.selection.scrollAt(speed)
	if !started || cx == nil {
		return
	}
	var tick func()
	tick = func() {
		step, ok := a.selection.scrollStep(gen)
		if !ok {
			return
		}
		if a.chatView != nil {
			a.chatView.NudgeScroll(step)
		}
		cx.AfterFunc(16*time.Millisecond, tick)
	}
	cx.AfterFunc(16*time.Millisecond, tick)
}

func (a *App) clearMessageSelectionPress() { a.selection.clearPress() }

// handleMessageRowMouseDown records the message row where a left click-down
// originated. Drag-to-select only arms when the pointer leaves that same row,
// so drags originating elsewhere (scrollbars, context menus, sidebars, inputs,
// or empty space) never trigger message selection.
func (a *App) handleMessageRowMouseDown(roomID id.RoomID, evID id.EventID, e core.MouseButtonEvent) {
	a.noteInput()
	if e.Button != core.MouseButtonLeft || evID == "" || !a.selection.started() {
		return
	}
	if a.isProgrammaticTimelineScroll() {
		a.clearMessageSelectionPress()
		return
	}
	if a.selection.dragging() {
		return
	}
	a.selection.press(evID)
}

func (a *App) handleMessageRowMouseUp(e core.MouseButtonEvent) {
	if e.Button != core.MouseButtonLeft {
		return
	}
	a.clearMessageSelectionPress()
	if a.selection.dragging() {
		a.endSelectionDrag()
	}
}

// handleMessageRowMouseLeave arms drag-to-select when a left-button drag that
// began on this message row leaves its hover boundary. Selection mode activates
// once the pointer actually crosses into another row so synthetic mouse-leave
// events (such as clicking an image or link that opens a modal) never trigger it.
func (a *App) handleMessageRowMouseLeave(roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if e.PressedButton != core.MouseButtonLeft {
		a.clearMessageSelectionPress()
		return
	}
	if a.isProgrammaticTimelineScroll() {
		a.clearMessageSelectionPress()
		return
	}
	if evID == "" || a.selection.dragging() {
		return
	}
	a.selection.leavePressed(evID)
}

func (a *App) handleMessageRowMouseEnter(cx *core.Scope, roomID id.RoomID, evID id.EventID, e core.MouseEvent) {
	if e.PressedButton != core.MouseButtonLeft {
		a.clearMessageSelectionPress()
		if a.selection.dragging() {
			a.endSelectionDrag()
		}
		return
	}
	if a.isProgrammaticTimelineScroll() {
		a.clearMessageSelectionPress()
		return
	}
	if evID == "" {
		return
	}
	if anchor := a.selection.armedAnchor(evID); anchor != "" {
		if cx != nil {
			cx.ClearTextSelection()
		}
		if !a.selection.activeUntracked() {
			a.holdSelectionStart(anchor)
			a.selection.startArmedDrag()
			a.applySelectionDragRange(roomID, evID)
			return
		}
		a.clearMessageSelectionPress()
		a.selection.beginDrag(anchor)
		a.applySelectionDragRange(roomID, evID)
		return
	}
	if a.selection.dragging() {
		a.applySelectionDragRange(roomID, evID)
	}
}

func (a *App) withSelectionTimeline(roomID id.RoomID, read func([]*state.Message)) {
	if p := a.previewFor(roomID); p != nil {
		read(p.history.GetUntracked().messages)
		return
	}
	a.store.WithRLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			read(ft.Messages)
		} else {
			read(st.Timelines[roomID])
		}
	})
}

func (a *App) applySelectionDragRange(roomID id.RoomID, toID id.EventID) {
	fromID := a.selection.dragAnchor()
	if roomID == "" || fromID == "" || toID == "" || a.store == nil {
		return
	}
	var rangeIDs []id.EventID
	a.withSelectionTimeline(roomID, func(tl []*state.Message) {
		fromIdx, toIdx := -1, -1
		for i, m := range tl {
			if m == nil || m.EventID == "" {
				continue
			}
			if m.EventID == fromID {
				fromIdx = i
			}
			if m.EventID == toID {
				toIdx = i
			}
		}
		if fromIdx < 0 || toIdx < 0 {
			rangeIDs = append(rangeIDs, fromID)
			if toID != fromID {
				rangeIDs = append(rangeIDs, toID)
			}
			return
		}
		if fromIdx > toIdx {
			fromIdx, toIdx = toIdx, fromIdx
		}
		for i := fromIdx; i <= toIdx; i++ {
			m := tl[i]
			if m == nil || m.EventID == "" || m.IsStatus {
				continue
			}
			rangeIDs = append(rangeIDs, m.EventID)
		}
	})
	a.selection.dragOver(rangeIDs)
}

func (a *App) selectedMessagesChronological(roomID id.RoomID) []*state.Message {
	if a.store == nil || roomID == "" {
		return nil
	}
	sel := a.selection.messagesUntracked()
	if len(sel) == 0 {
		return nil
	}
	var out []*state.Message
	a.withSelectionTimeline(roomID, func(tl []*state.Message) {
		for _, m := range tl {
			if m != nil && m.EventID != "" && sel[m.EventID] {
				cp := *m
				out = append(out, &cp)
			}
		}
	})
	return out
}

func (a *App) canDeleteSelectedMessages() bool {
	if a.store == nil || a.selectedMessageCount() == 0 {
		return false
	}
	msgs := a.selectedMessagesChronological(a.selectedRoom.Get())
	if len(msgs) == 0 {
		return false
	}
	for _, m := range msgs {
		if !a.canDeleteMessage(m) {
			return false
		}
	}
	return true
}

type batchDeleteProgress struct{ done, total int }

func (p batchDeleteProgress) running() bool { return p.total > 0 }

func (a *App) deleteSelectedMessages(cx *core.Scope) {
	msgs := a.selectedMessagesChronological(a.selectedRoom.GetUntracked())
	if len(msgs) == 0 || a.batchDelete.GetUntracked().running() {
		return
	}
	for _, m := range msgs {
		if !a.canDeleteMessage(m) {
			return
		}
	}
	if len(msgs) == 1 {
		a.clearMessageSelection()
		a.startDeleteMessage(msgs[0])
		return
	}
	if a.matrix == nil {
		return
	}
	total := len(msgs)
	a.batchDelete.Set(batchDeleteProgress{total: total})
	svc := a.matrix
	go func() {
		var firstErr error
		for i, m := range msgs {
			if err := svc.RedactMessage(context.Background(), m.RoomID, m.EventID, ""); err != nil && firstErr == nil {
				firstErr = err
			}
			done := i + 1
			cx.Post(func() { a.batchDelete.Set(batchDeleteProgress{done: done, total: total}) })
		}
		cx.Post(func() {
			a.batchDelete.Set(batchDeleteProgress{})
			a.clearMessageSelection()
			if firstErr != nil {
				a.showErrorToast(firstErr, locales.ModalDeleteFailed(cx, formatMatrixError(locales.For(cx), firstErr)))
			}
		})
	}()
}

func (a *App) copySelectedConversation(cx *core.Scope) {
	msgs := a.selectedMessagesChronological(a.selectedRoom.GetUntracked())
	if len(msgs) == 0 {
		return
	}
	loc := locales.For(cx)
	lines := make([]string, 0, len(msgs))
	for _, m := range msgs {
		sender := m.SenderName
		if sender == "" {
			sender = string(m.Sender)
		}
		ts := locales.TimeShort(cx, m.Timestamp.Local())
		body := strings.TrimSpace(formatMessageBodyText(loc, m))
		if body == "" {
			continue
		}
		lines = append(lines, fmt.Sprintf("%s [%s]: %s", sender, ts, body))
	}
	if len(lines) > 0 {
		cx.SetClipboard(strings.Join(lines, "\n"))
		a.showToast(locales.MsgSelectCopied(cx, len(msgs)))
	}
	a.clearMessageSelection()
}

func messageSelectedBG(p theme.Roles) core.Color {
	if !p.View.Dark() {
		return p.Accent.Faded(0.11)
	}
	return p.Accent.Faded(0.14)
}

func messageSelectedHoverBG(p theme.Roles) core.Color {
	if !p.View.Dark() {
		return p.Accent.Faded(0.16)
	}
	return p.Accent.Faded(0.19)
}

// adwMessageSelectCheckbox renders a Libadwaita-style circular checkbox on
// the right side of every message row while multi-message selection is active.
func (a *App) adwMessageSelectCheckbox(cx *core.Scope, selected func() bool) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Width:          core.Pt(uiPt(20)),
				Height:         core.Pt(uiPt(20)),
				CornerRadius:   uiPt(999),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			}
			if selected() {
				st.Background = p.Accent
			} else {
				st.Background = core.Transparent
				st.BorderWidth = uiPt(1.5)
				st.BorderColor = p.TextFaint
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: selected,
				Then: func(cx *core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Check(),
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(12),
								Color:      a.roles().OnAccent,
								FlexShrink: core.NoShrink,
							}
						},
					}
				},
			},
		},
	}
}

// messageSelectionBar replaces the chat composer with an accent-colored
// action bar while one or more messages are selected.
func (a *App) messageSelectionBar(cx *core.Scope) core.Node {
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.clearMessageSelection)
	cx.OnKeyWith("mod+c", core.KeyOptions{When: core.KeyAlways}, func() {
		a.copySelectedConversation(cx)
	})

	barHover := func(p theme.Roles) core.Color {
		if p.Accent.Dark() {
			return core.RGBA(0xffffff, 0.18)
		}
		return core.RGBA(0x000000, 0.14)
	}

	barIconButton := func(icon func() *core.SVG, label func() string, onPress func()) core.Node {
		return core.View{
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Role:      core.RoleButton,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Width:          core.Pt(uiPt(32)),
					Height:         core.Pt(uiPt(32)),
					CornerRadius:   uiPt(8),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: barHover(p)},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(15), Color: a.roles().OnAccent}
					},
				},
			},
		}
	}

	barActionButton := func(icon func() *core.SVG, label func() string, onPress func()) core.Node {
		return core.View{
			LabelFunc: label,
			Role:      core.RoleButton,
			OnPress:   func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					Height:         core.Pt(uiPt(32)),
					Padding:        edgesXY(uiPt(10), 0),
					CornerRadius:   uiPt(8),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            uiPt(6),
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: barHover(p)},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: icon(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: uiPt(14), Color: a.roles().OnAccent}
					},
				},
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FontSize:   uiPt(13.5),
							FontWeight: core.FontWeightBold,
							Color:      a.roles().OnAccent,
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "message-selection-bar",
		Style: core.Style{
			FlexShrink: core.NoShrink,
			Padding:    core.Edges{Left: uiPt(18), Top: uiPt(6), Right: uiPt(18), Bottom: uiPt(16)},
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Height:         core.Pt(uiPt(46)),
						CornerRadius:   uiPt(12),
						Background:     a.roles().Accent,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        edgesXY(uiPt(8), 0),
						Gap:            uiPt(8),
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)},
						Children: []core.Node{
							barIconButton(lucide.X, func() string { return locales.CommonClose(cx) }, a.clearMessageSelection),
							core.Text{
								ContentFunc: func() string {
									n := a.selectedMessageCount()
									if a.isMobileLayout() {
										return strconv.Itoa(n)
									}
									return locales.MsgSelectCount(cx, n)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   uiPt(13.5),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().OnAccent,
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
						Children: []core.Node{
							core.Show{
								When: a.canDeleteSelectedMessages,
								Then: func(delCx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return a.batchDelete.Get().running() },
										Then: func(*core.Scope) core.Node {
											return core.View{
												TestID: "message-selection-delete-progress",
												Style:  core.Style{Width: core.Pt(uiPt(32)), Height: core.Pt(uiPt(32)), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
												Children: []core.Node{
													nsui.ProgressRing{
														Value: func() float32 {
															p := a.batchDelete.Get()
															return float32(p.done) * 100 / float32(p.total)
														},
														Size:      uiPt(18),
														LineWidth: uiPt(2.2),
														Tint:      func() core.Color { return a.roles().OnAccent },
													},
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return barIconButton(lucide.Trash, func() string { return locales.MsgDelete(delCx) }, func() {
												a.deleteSelectedMessages(delCx)
											})
										},
									}
								},
							},
							barActionButton(lucide.Image, func() string { return locales.MsgSelectExportImage(cx) }, func() {
								a.startExportSelectedMessagesImage(cx)
							}),
							core.Show{
								When: a.canForwardSelectedMessages,
								Then: func(fwdCx *core.Scope) core.Node {
									return barActionButton(lucide.Forward, func() string { return locales.MsgForward(fwdCx) }, a.forwardSelectedMessages)
								},
							},
							barActionButton(lucide.Copy, func() string { return locales.MsgSelectCopy(cx) }, func() {
								a.copySelectedConversation(cx)
							}),
						},
					},
				},
			},
		},
	}
}

const (
	exportCardMinWidth  core.Points = 360
	exportCardMaxWidth  core.Points = 640
	exportCardMaxHeight core.Points = 12000
	exportCardMarginY   core.Points = 48
	exportCardMarginX   core.Points = 64
)
