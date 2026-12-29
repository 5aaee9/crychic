// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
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

func (a *App) hasSelectedMessagesUntracked() bool { return a.selection.activeUntracked() }

func (a *App) clearMessageSelection() {
	a.selection.clear()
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
		mobile.PlayHaptic(cx, mobile.HapticHeavy)
	}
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
	a.updateSelectionEdgeScrollWith(cx, localY, viewportH, nil)
}

func (a *App) updateSelectionEdgeScrollWith(cx *core.Scope, localY, viewportH core.Points, onTick func()) {
	if !a.selection.dragging() {
		a.selection.stopScroll()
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
		if onTick != nil {
			onTick()
		}
		cx.AfterFunc(16*time.Millisecond, tick)
	}
	cx.AfterFunc(16*time.Millisecond, tick)
}

// updateTouchSelectionDrag updates the active touch drag-selection range and
// edge auto-scroll for the finger at pageY.
func (a *App) updateTouchSelectionDrag(cx *core.Scope, roomID id.RoomID, pageY core.Points, lastPageY *core.Points) {
	if !a.selection.dragging() || a.chatView == nil {
		a.selection.stopScroll()
		return
	}
	*lastPageY = pageY
	evID, localY, viewportH, ok := a.chatView.EventIDAtPageY(pageY)
	if !ok {
		return
	}
	if evID != "" {
		a.applySelectionDragRange(roomID, evID)
	}
	a.updateSelectionEdgeScrollWith(cx, localY, viewportH, func() {
		if !a.selection.dragging() || a.chatView == nil {
			return
		}
		if nextID, _, _, ok := a.chatView.EventIDAtPageY(*lastPageY); ok && nextID != "" {
			a.applySelectionDragRange(roomID, nextID)
		}
	})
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
	if a.store == nil || a.selectedMessageCount() == 0 || a.batchDelete.Get().running() {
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

func (a *App) messageSelectionHeader(cx *core.Scope) core.Node {
	return core.View{
		TestID: "message-selection-header",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexGrow: 1, Gap: uiPt(headerTitleGap)},
		Children: []core.Node{
			a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.MsgSelectCancel(cx) }, nil, a.clearMessageSelection),
			core.Text{
				ContentFunc:           func() string { return locales.MsgSelectCount(cx, a.selectedMessageCount()) },
				MaxLines:              1,
				MaxFontSizeMultiplier: chromeMaxFontScale,
				EllipsizeMode:         core.EllipsizeTail,
				StyleFunc: func() core.Style {
					return core.Style{FlexShrink: core.Shrink(1), FontSize: uiPt(headerTitleSize), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
				},
			},
			// Deletion can start in the overflow menu, which closes immediately.
			core.Show{
				When: func() bool { return a.batchDelete.Get().running() },
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID: "message-selection-delete-progress",
						Children: []core.Node{nsui.ProgressRing{
							Value: func() float32 {
								progress := a.batchDelete.Get()
								return float32(progress.done) * 100 / float32(progress.total)
							},
							Size: uiPt(18), LineWidth: uiPt(2.2),
							Tint: func() core.Color { return a.roles().Accent },
						}},
					}
				},
			},
		},
	}
}

func (a *App) messageSelectionBar(cx *core.Scope) core.Node {
	cx.OnKeyWith("escape", core.KeyOptions{When: core.KeyAlways}, a.clearMessageSelection)
	cx.OnKeyWith("mod+c", core.KeyOptions{When: core.KeyAlways}, func() {
		a.copySelectedConversation(cx)
	})

	const minActionWidth, gap = 60, 4
	actions := []selectionAction{
		{icon: lucide.Copy, label: locales.MsgSelectCopy, run: func() { a.copySelectedConversation(cx) }},
		{icon: lucide.Forward, label: locales.MsgForward, run: a.forwardSelectedMessages, available: core.NewMemo(cx, a.canForwardSelectedMessages).Get},
		{icon: lucide.Image, label: locales.MsgSelectGenerateImage, run: func() { a.startExportSelectedMessagesImage(cx) }},
		{icon: lucide.Trash, label: locales.MsgDelete, run: func() { a.deleteSelectedMessages(cx) }, available: core.NewMemo(cx, a.canDeleteSelectedMessages).Get, destructive: true},
	}
	slots := core.NewSignal(cx, 1)
	buttons := core.Dynamic(func(cx *core.Scope) core.Node {
		var available []selectionAction
		for _, action := range actions {
			if action.available == nil || action.available() {
				available = append(available, action)
			}
		}
		return a.selectionButtons(cx, available, slots.Get())
	})
	return core.View{
		TestID: "message-selection-bar",
		StyleFunc: func() core.Style {
			side := a.chatComposerSideInset()
			return core.Style{
				FlexShrink: core.NoShrink,
				Padding:    core.Edges{Left: side, Top: uiPt(6), Right: side, Bottom: uiPt(16)},
			}
		},
		Children: []core.Node{
			core.View{
				OnLayout: func(bounds core.Bounds) {
					capacity := int((bounds.Size.Width + uiPt(gap)) / uiPt(minActionWidth+gap))
					slots.Set(min(len(actions), max(1, capacity)))
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Height: core.Pt(uiPt(46)), Direction: core.Row, Gap: uiPt(gap),
						AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
						Borders: core.Edges{Top: 1}, BorderColor: a.roles().Hairline,
					}
				},
				Children: []core.Node{buttons},
			},
		},
	}
}

type selectionAction struct {
	icon        func() *core.SVG
	label       func(*core.Scope) string
	run         func()
	available   func() bool
	destructive bool
}

func (a *App) selectionButtons(cx *core.Scope, actions []selectionAction, slots int) core.Node {
	style := func() core.Style {
		p := a.roles()
		return core.Style{
			FlexGrow: 1, FlexBasis: core.Pt(0), MaxWidth: core.Pt(uiPt(88)), Height: core.Pt(uiPt(44)),
			AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
			CornerRadius: uiPt(8), Cursor: core.CursorPointer,
			Hover: &core.Style{Background: p.Hover}, Active: &core.Style{Background: p.Active},
		}
	}
	icon := func(svg func() *core.SVG) core.Node {
		return core.Icon{SVG: svg(), StyleFunc: func() core.Style {
			return core.Style{FontSize: uiPt(18), Color: a.roles().Text}
		}}
	}
	shown := len(actions)
	if shown > slots {
		shown = slots - 1
	}
	var buttons core.Group
	for _, action := range actions[:shown] {
		label := func() string { return action.label(cx) }
		buttons = append(buttons, core.View{
			Role: core.RoleButton, LabelFunc: label, Tooltip: a.tooltipFunc(label),
			OnPress: func(core.PressEvent) { action.run() }, StyleFunc: style,
			Children: []core.Node{icon(action.icon)},
		})
	}
	if shown < len(actions) {
		var items []core.Node
		for _, action := range actions[shown:] {
			item := a.adwContextMenuItemFunc
			if action.destructive {
				item = a.adwContextMenuDestructiveItemFunc
			}
			items = append(items, item(action.icon, func() string { return action.label(cx) }, action.run))
		}
		label := func() string { return locales.ChatMoreActions(cx) }
		menu := a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, "message-selection-more", icon(lucide.EllipsisVertical), items...)
		menu.StyleFunc = style
		menu.Tooltip = a.tooltipFunc(label)
		menu.Placement = core.PlaceTop
		menu.StartingStyle = menuEnterStyle(motionFromBelow)
		buttons = append(buttons, menu)
	}
	return buttons
}

const (
	exportCardMinWidth  core.Points = 360
	exportCardMaxWidth  core.Points = 640
	exportCardMaxHeight core.Points = 12000
	exportCardMarginY   core.Points = 48
	exportCardMarginX   core.Points = 64
)
