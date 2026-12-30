// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/mobile"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// MaxCells is shared across all 25 pools, in addition to visible rows.
const chatSpareCells = 64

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
	pool, ok := r.Type().(chatRowPool)
	if !ok {
		return a.messageRow(cx, slot, highlighter, nil)
	}
	if pool.kind >= chatRowPoolStatus || pool.compact {
		return a.messageRowForPool(cx, slot, pool, highlighter, nil)
	}

	var (
		hasBodyY     bool
		lastBodyY    core.Points
		lastHasReply bool
	)
	cx.Effect(func() {
		snap := snapMemo.Get()
		msg := snap.Msg
		if hasBodyY && !snap.Compact && snap.Key != "" && lastHasReply == (msg != nil && msg.ReplyTo != nil) {
			a.chatView.setHeadBodyY(snap.Key, lastBodyY)
		}
	})
	return a.messageRowForPool(cx, slot, pool, highlighter, func(y core.Points) {
		snap := snapMemo.GetUntracked()
		if !snap.Compact && snap.Key != "" {
			hasBodyY = true
			lastBodyY = y
			lastHasReply = snap.Msg != nil && snap.Msg.ReplyTo != nil
			a.chatView.setHeadBodyY(snap.Key, y)
		}
	})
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

func (a *App) messageRow(cx *core.Scope, slot *chatRowSlot, highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	return a.messageRowForPool(cx, slot, slot.getUntracked().pool(), highlighter, onHeadBodyLayout)
}

type messageRowContent struct {
	pool               chatRowPool
	snapshot           func() chatRowSnapshot
	viewportW          *core.Signal[core.Points]
	highlighter        textview.Highlighter
	onHeadBodyLayout   func(core.Points)
	inThread           bool
	displayOnly        bool
	meta               func() messageMeta
	replacement        func() (messageTranslation, bool)
	translation        func() messageTranslation
	pointerEvents      func() core.PointerEvents
	selected           func() bool
	hovered            func() bool
	swipeStyle         *core.AnimatedStyle
	fade               func() core.Node
	bodyRef, senderRef *core.Ref
	onSelection        func(*core.Ref) func(core.TextSelection)
	hoveredLink        *core.Signal[string]
}

func (row *messageRowContent) message() *state.Message { return row.snapshot().Msg }

func (row *messageRowContent) availableWidth() core.Points {
	if row.viewportW == nil {
		return 0
	}
	return messageContentWidth(row.viewportW.Get())
}

func (row *messageRowContent) box() chatRowBox {
	if row.viewportW == nil {
		p := uiPt(messageRowPadLeft)
		return chatRowBox{padL: p, padR: p}
	}
	return chatRowBoxLayout(row.viewportW.Get())
}

func (a *App) structuralRow(cx *core.Scope, row *messageRowContent) core.Node {
	snapAt := row.snapshot
	switch row.pool.kind {
	case chatRowPoolStatus, chatRowPoolCallStatus, chatRowPoolVerificationStatus:
		return a.statusMessageRow(cx, row.pool.kind, snapAt, row.displayOnly)
	case chatRowPoolStatusGroup:
		return a.statusGroupRow(cx, snapAt, row.displayOnly)
	case chatRowPoolIgnored:
		return a.ignoredMessageRow(cx, snapAt)
	case chatRowPoolUnreadDivider:
		return a.unreadDividerRow(cx)
	case chatRowPoolDayDivider:
		return a.dayDividerRow(cx, func() int64 { return snapAt().Day })
	}
	return nil
}

func (a *App) messageRowForPool(cx *core.Scope, slot *chatRowSlot, pool chatRowPool, highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	row := &messageRowContent{
		pool: pool, snapshot: slot.get, viewportW: slot.viewportW, inThread: slot.inThread,
		highlighter: highlighter, onHeadBodyLayout: onHeadBodyLayout, pointerEvents: a.messageContentPointerEvents,
	}
	if structural := a.structuralRow(cx, row); structural != nil {
		return structural
	}
	a.bindMessageBodyTranslation(cx, row)
	row.meta = a.projectMessageMeta(cx, row)
	return a.interactiveMessageRow(cx, row)
}

func (a *App) messageDisplayRow(cx *core.Scope, snap chatRowSnapshot, viewportW *core.Signal[core.Points], highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	row := &messageRowContent{
		pool: snap.pool(), snapshot: func() chatRowSnapshot { return snap }, viewportW: viewportW,
		highlighter: highlighter, onHeadBodyLayout: onHeadBodyLayout, displayOnly: true,
		pointerEvents: func() core.PointerEvents { return core.PointerEventsNone },
	}
	if structural := a.structuralRow(cx, row); structural != nil {
		return core.View{PointerEvents: core.PointerEventsNone, Children: []core.Node{structural}}
	}
	row.meta = a.projectMessageMeta(cx, row)
	return core.View{
		TestID:        "message-row",
		PointerEvents: core.PointerEventsNone,
		StyleFunc:     func() core.Style { return a.messageBoxStyle(row) },
		Children:      []core.Node{a.messageContents(cx, row)},
	}
}

func (a *App) messageBoxStyle(row *messageRowContent) core.Style {
	snap := row.snapshot()
	box := row.box()
	margin := core.Edges{Left: box.marginL, Right: box.marginR}
	pad := core.Edges{Left: box.padL, Right: box.padR, Bottom: uiPt(messageRowPadBottom)}
	if row.pool.compact {
		pad.Top = uiPt(2)
	} else {
		margin.Top, pad.Top = a.messageRowHeadSpacing()
	}
	var corners core.Corners
	if box.radius > 0 {
		if !row.displayOnly && row.selected() {
			if !snap.Compact || !a.isMessageSelected(snap.PrevEventID) {
				corners.TopLeft, corners.TopRight = box.radius, box.radius
			}
			if !snap.CompactNext || !a.isMessageSelected(snap.NextEventID) {
				corners.BottomLeft, corners.BottomRight = box.radius, box.radius
			}
		} else {
			corners = core.Corners{TopLeft: box.radius, TopRight: box.radius, BottomRight: box.radius, BottomLeft: box.radius}
		}
	}
	return core.Style{
		AlignSelf:   core.AlignStretch,
		Position:    core.Relative,
		Margin:      margin,
		Padding:     pad,
		CornerRadii: corners,
	}
}

func (a *App) messageDisplayAvatar(cx *core.Scope, top, inset func() core.Points, head chatHeadSnapshot) core.Node {
	view := core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			left := uiPt(messageRowPadLeft)
			if inset != nil {
				left = inset()
			}
			return core.Style{
				Position: core.Absolute,
				Left:     core.Pt(left),
				Top:      core.Pt(top()),
				Width:    core.Pt(uiPt(messageAvatarSize)),
				Height:   core.Pt(uiPt(messageAvatarSize)),
			}
		},
		Children: []core.Node{a.adwAvatar(
			cx,
			func() id.ContentURIString { return head.AvatarMXC },
			func() string { return head.Abbr },
			func() int { return head.ColorIdx },
			uiPt(messageAvatarSize), uiPt(999), uiPt(14),
		)},
	}
	if head.ProfileBadge {
		view.TestID = "pmp-original-avatar"
		view.Children = append(view.Children, a.adwAvatarBadge(
			cx,
			func() id.ContentURIString { return head.AccountAvatarMXC },
			func() string { return head.AccountAbbr },
			func() int { return head.AccountColorIdx },
			uiPt(16), func() core.Color { return a.roles().View }, nil,
		))
	}
	return view
}

func (a *App) interactiveMessageRow(cx *core.Scope, row *messageRowContent) core.Node {
	msgAt, snapAt := row.message, row.snapshot
	rowHovered := core.NewSignal(cx, false)
	row.hovered = rowHovered.Get
	swipe := a.bindMessageReplySwipe(cx, row)
	selectedText := core.NewLinkedSignal(cx, func() string { _ = snapAt().Key; return "" })
	selectionBounds := core.NewLinkedSignal(cx, func() core.Bounds { _ = snapAt().Key; return core.Bounds{} })
	selectionReset := newScopeTimer(cx)
	selectionJustCleared := false
	// touchHolding is whether the finger that selected this row is still down.
	touchHolding := false
	bodySelectionRef := new(core.Ref)
	senderSelectionRef := new(core.Ref)
	updateTextSelectionFor := func(ref *core.Ref) func(core.TextSelection) {
		return func(sel core.TextSelection) {
			if sel.Text != "" && touchHolding {
				// iOS selects the word under the finger after a longer hold than
				// the row's, whether or not the row cleared the selection.
				cx.ClearTextSelection()
				return
			}
			if sel.Text == "" && selectedText.GetUntracked() != "" {
				selectionJustCleared = true
				selectionReset.After(0, func() { selectionJustCleared = false })
			} else if sel.Text != "" {
				selectionReset.Cancel()
				selectionJustCleared = false
			}
			selectedText.Set(sel.Text)
			if sel.Text == "" || sel.Bounds.Size.Height <= 0 {
				selectionBounds.Set(core.Bounds{})
				return
			}
			if vb, ok := ref.Bounds(); ok {
				b := sel.Bounds
				b.Origin.X += vb.Origin.X
				b.Origin.Y += vb.Origin.Y
				selectionBounds.Set(b)
			} else {
				selectionBounds.Set(core.Bounds{})
			}
		}
	}

	rowSelected := core.NewMemo(cx, func() bool {
		if m := msgAt(); m != nil {
			return a.isMessageSelected(m.EventID)
		}
		return false
	})
	isMsgSelected := rowSelected.Get
	row.hoveredLink = core.NewSignal(cx, "")
	contextMenuOpen := core.NewSignal(cx, false)

	rowMouseEnter := func(e core.MouseEvent) {
		rowHovered.Set(true)
		if m := msgAt(); m != nil && m.EventID != "" {
			a.handleMessageRowMouseEnter(cx, m.RoomID, m.EventID, e)
		}
	}
	rowMouseLeave := func(e core.MouseEvent) {
		rowHovered.Set(false)
		if m := msgAt(); m != nil && m.EventID != "" {
			a.handleMessageRowMouseLeave(m.RoomID, m.EventID, e)
		}
	}

	var openMenuAt func(core.Point)
	rowRef := new(core.Ref)

	// Touch hold state: enters selection mode (or selects an unselected row)
	// after holding a finger still for 450ms, without triggering on reaction pills
	// or already-selected rows (which reserve long-touch for text selection).
	const (
		touchSelectHold        = 450 * time.Millisecond
		touchSelectHoldMobile  = 350 * time.Millisecond
		touchSelectSlopSquared = core.Points(64) // 8pt
	)
	touchHold := newScopeTimer(cx)
	var (
		touchHoldAt    core.Point
		touchHoldFired bool
	)

	// Per-press interaction flags for rowView:
	//   selDragged:       mouse OnPressDown already toggled & started drag-paint.
	//   textClickArmed:   mouse-down landed on a selected row and was NOT handled by
	//                     OnPressDown (i.e. selectPress took it on selectable text),
	//                     so a stationary MouseUp toggles deselection cleanly once.
	var (
		selDragged     bool
		textClickArmed bool
		textClickStart core.Point
	)

	touchHitsSelectableText := func(at core.Point) bool {
		for _, ref := range []*core.Ref{bodySelectionRef, senderSelectionRef} {
			if b, ok := ref.Bounds(); ok && b.Size.Width > 0 && b.Size.Height > 0 &&
				at.X >= b.Origin.X && at.X <= b.Origin.X+b.Size.Width &&
				at.Y >= b.Origin.Y && at.Y <= b.Origin.Y+b.Size.Height {
				return true
			}
		}
		return false
	}

	row.selected = isMsgSelected
	row.bodyRef, row.senderRef = bodySelectionRef, senderSelectionRef
	row.onSelection = updateTextSelectionFor
	rowView := core.View{
		Ref:    rowRef,
		TestID: "message-row",
		OnTouch: func(e core.TouchEvent) {
			if len(e.Touches) == 0 || e.Touches[0].Pointer != core.PointerTouch {
				touchHold.Cancel()
				touchHolding = false
				return
			}
			at := e.Touches[0].PagePosition
			switch e.Phase {
			case core.TouchStart:
				touchHold.Cancel()
				touchHoldFired, touchHolding = false, false
				if len(e.Touches) != 1 || a.reactionPillTouchActive {
					return
				}
				m := msgAt()
				if m == nil || m.EventID == "" {
					return
				}
				// On an already-selected row, reserve long-press over selectable
				// text for free text selection instead of deselecting the row.
				if a.isMessageSelected(m.EventID) && touchHitsSelectableText(at) {
					return
				}
				touchHoldAt = at
				holdDelay := touchSelectHold
				if isMobilePlatform(cx) {
					holdDelay = touchSelectHoldMobile
				}
				touchHold.After(holdDelay, func() {
					cur := msgAt()
					if cur == nil || cur.EventID == "" {
						return
					}
					if a.isMessageSelected(cur.EventID) && (selectedText.GetUntracked() != "" || touchHitsSelectableText(touchHoldAt)) {
						return
					}
					touchHoldFired, touchHolding = true, true
					a.noteInput()
					cx.ClearTextSelection()
					rowRef.CancelPress()
					if a.beginSelectionDrag(cur.RoomID, cur.EventID) {
						mobile.PlayHaptic(cx, mobile.HapticHeavy)
						return
					}
					if !a.hasSelectedMessagesUntracked() {
						a.startMessageSelection(cx, cur.EventID)
						return
					}
					mobile.PlayHaptic(cx, mobile.HapticHeavy)
					a.toggleMessageSelection(cur.EventID)
				})
			case core.TouchMove:
				if dx, dy := at.X-touchHoldAt.X, at.Y-touchHoldAt.Y; dx*dx+dy*dy > uiPt(touchSelectSlopSquared) {
					touchHold.Cancel()
				}
			default:
				touchHold.Cancel()
				touchHolding = false
				if touchHoldFired && a.selection.dragging() {
					a.endSelectionDrag()
				}
			}
		},
		OnPressDown: func(e core.PressEvent) {
			selDragged = false
			textClickArmed = false
			if a.hasSelectedMessagesUntracked() && e.Pointer != core.PointerTouch && !isMobilePlatform(cx) {
				if m := msgAt(); m != nil && m.EventID != "" {
					selDragged = a.beginSelectionDrag(m.RoomID, m.EventID)
				}
			}
		},
		OnPress: func(e core.PressEvent) {
			if touchHoldFired {
				touchHoldFired = false
				return
			}
			if a.hasSelectedMessagesUntracked() {
				if !selDragged {
					if m := msgAt(); m != nil && m.EventID != "" {
						a.toggleMessageSelection(m.EventID)
					}
				}
				selDragged = false
				return
			}
			if e.Pointer == core.PointerTouch || isMobilePlatform(cx) {
				a.noteInput()
				if openMenuAt != nil {
					openMenuAt(e.PagePosition)
				}
			}
		},
		OnMouseDown: func(e core.MouseButtonEvent) {
			if a.backMouseButton(cx, e) {
				return
			}
			if e.Button == core.MouseButtonMiddle {
				a.noteInput()
				if m := msgAt(); m != nil && m.EventID != "" && !a.hasSelectedMessagesUntracked() && a.canComposeIn(m.RoomID) {
					cs := a.composerForMessage(m)
					if row.inThread {
						cs = a.threadComposer
					}
					a.startReplyToMessage(cs, m)
				}
				return
			}
			textClickArmed = false
			if selectionJustCleared {
				selectionReset.Cancel()
				selectionJustCleared = false
			} else if e.Button == core.MouseButtonLeft && a.hasSelectedMessagesUntracked() {
				if m := msgAt(); m != nil && m.EventID != "" && a.isMessageSelected(m.EventID) {
					textClickArmed = true
					textClickStart = e.PagePosition
				}
			}
			if m := msgAt(); m != nil && m.EventID != "" {
				a.handleMessageRowMouseDown(m.RoomID, m.EventID, e)
			}
		},
		OnMouseUp: func(e core.MouseButtonEvent) {
			if e.Button == core.MouseButtonLeft && textClickArmed {
				textClickArmed = false
				if a.hasSelectedMessagesUntracked() && selectedText.GetUntracked() == "" {
					dx, dy := e.PagePosition.X-textClickStart.X, e.PagePosition.Y-textClickStart.Y
					if dx*dx+dy*dy <= uiPt(36) {
						if m := msgAt(); m != nil && m.EventID != "" {
							a.toggleMessageSelection(m.EventID)
						}
					}
				}
			}
			a.handleMessageRowMouseUp(e)
		},
		OnMouseEnter: rowMouseEnter,
		OnMouseLeave: rowMouseLeave,
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			hoverBG := p.Hover
			menuOpen := contextMenuOpen.Get()
			composerTarget := false
			if m := msgAt(); m != nil && m.EventID != "" {
				cs := a.composer
				if row.inThread {
					cs = a.threadComposer
				}
				if cs != nil {
					if cs.replyTo != nil {
						if r := cs.replyTo.Get(); r != nil && r.EventID == m.EventID {
							composerTarget = true
						}
					}
					if !composerTarget && cs.editing != nil {
						if ed := cs.editing.Get(); ed != nil && ed.EventID == m.EventID {
							composerTarget = true
						}
					}
				}
			}
			progress := float32(0)
			if isMsgSelected() {
				progress = a.selection.back.Get()
				bg = messageSelectedBG(p).Faded(1 - progress)
				hoverBG = messageSelectedHoverBG(p).Faded(1 - progress)
				if menuOpen {
					bg = hoverBG
				}
			} else if m := msgAt(); m != nil && m.EventID != "" && a.highlightedEvent != nil && a.highlightedEvent.Get() == m.EventID {
				bg = p.Active
			} else if menuOpen || composerTarget {
				bg = p.Active
				hoverBG = p.Active
			}
			style := a.messageBoxStyle(row)
			style.Background = bg
			style.Hover = &core.Style{Background: hoverBG}
			if progress == 0 {
				style.Transition = motionTransitionBg()
			}
			return style
		},
		Children: []core.Node{
			a.messageContents(cx, row),
			a.messageSelectionIndicator(row),
			a.messageSwipeIndicator(row, swipe),
			a.messageRowSelectionBar(cx, row, selectedText, selectionBounds),
			a.messageSelectionOverlay(row, rowMouseEnter),
		},
	}

	swipe.Apply(&rowView)
	return a.messageRowContextMenu(cx, row, rowView, selectedText, contextMenuOpen, &openMenuAt)
}

func (a *App) messageContents(cx *core.Scope, row *messageRowContent) core.Node {
	msgAt, availableWidth := row.message, row.availableWidth
	reactions := a.messageRowReactions(cx, row)
	hasReactions := func() bool { return len(reactions()) > 0 }
	showTrailingMeta := func() bool { return row.meta().trailing }
	trailingMetaSize := core.NewSignal(cx, core.Size{})
	richEndsInParagraph := core.NewSignal(cx, true)
	trailingMetaWidth := func() core.Points {
		if w := trailingMetaSize.Get().Width; w > 0 {
			return w
		}
		return estimateTrailingMetaWidth(msgAt(), row.pool.compact)
	}
	trailingMetaHeight := func() core.Points {
		if h := trailingMetaSize.Get().Height; h > 0 {
			return h
		}
		return max(uiPt(21), a.chatTextPt(uiPt(21)))
	}
	linkPreviewNode, linkPreviewVisible := a.messageLinkPreview(cx, row)
	showBodyTrailingMeta := func() bool {
		return showTrailingMeta() && !hasReactions() && !linkPreviewVisible()
	}
	showLinkPreviewTrailingMeta := func() bool {
		return showTrailingMeta() && !hasReactions() && linkPreviewVisible()
	}
	metaMode := func() trailingMetaMode {
		if !showBodyTrailingMeta() {
			return trailingMetaBeside
		}
		m := msgAt()
		if m != nil && showMessageBodyText(m) && !m.IsIgnored && !m.IsRedacted {
			if !row.usesRichBody(m) || richEndsInParagraph.Get() {
				return trailingMetaInline
			}
		}
		avail := availableWidth()
		natW := a.trailingMetaContentNaturalWidth(m, avail, false)
		if !trailingMetaFitsBeside(avail, natW, trailingMetaWidth()+uiPt(trailingMetaGap)) {
			return trailingMetaBelow
		}
		return trailingMetaBeside
	}
	linkPreviewMetaMode := func() trailingMetaMode {
		if !showLinkPreviewTrailingMeta() {
			return trailingMetaBeside
		}
		avail := availableWidth()
		natW := a.trailingMetaContentNaturalWidth(msgAt(), avail, true)
		if !trailingMetaFitsBeside(avail, natW, trailingMetaWidth()+uiPt(trailingMetaGap)) {
			return trailingMetaBelow
		}
		return trailingMetaBeside
	}
	trailingSpacer := &core.View{
		PointerEvents: core.PointerEventsNone,
		StyleFunc: func() core.Style {
			return core.Style{
				Width:         core.Pt(trailingMetaWidth() + uiPt(trailingMetaInlineGap)),
				Height:        core.Pt(trailingMetaHeight()),
				VerticalAlign: core.VerticalAlignMiddle,
			}
		},
	}
	buildTrailingMeta := func(tcx *core.Scope, modeFn func() trailingMetaMode) core.Node {
		receiptsRow := a.messageReadReceipts(tcx, row)
		return core.View{
			OnLayout: func(b core.Bounds) {
				if b.Size.Width > 0 && b.Size.Height > 0 && trailingMetaSize.GetUntracked() != b.Size {
					trailingMetaSize.Set(b.Size)
				}
			},
			StyleFunc: func() core.Style {
				st := core.Style{
					Direction:     core.Row,
					AlignItems:    core.AlignEnd,
					FlexShrink:    core.NoShrink,
					Gap:           uiPt(trailingMetaGap),
					PointerEvents: row.pointerEvents(),
				}
				if modeFn != nil {
					switch modeFn() {
					case trailingMetaInline:
						st.Position = core.Absolute
						st.Right = core.Pt(0)
						st.Bottom = core.Pt(0)
					case trailingMetaBelow:
						st.AlignSelf = core.AlignEnd
					}
				}
				return st
			},
			Children: []core.Node{
				a.messageBadges(tcx, row, true),
				receiptsRow,
			},
		}
	}
	trailingMeta := core.Show{
		When: showBodyTrailingMeta,
		Then: func(tcx *core.Scope) core.Node {
			return buildTrailingMeta(tcx, metaMode)
		},
	}
	linkPreviewRow := core.Show{
		When: linkPreviewVisible,
		Then: func(*core.Scope) core.Node {
			return core.View{
				StyleFunc: func() core.Style {
					if linkPreviewMetaMode() == trailingMetaBelow {
						return core.Style{
							Direction:  core.Column,
							AlignItems: core.AlignStretch,
							Gap:        uiPt(4),
							Margin:     core.Edges{Top: uiPt(2)},
						}
					}
					st := core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignEnd,
						Margin:     core.Edges{Top: uiPt(2)},
					}
					if showLinkPreviewTrailingMeta() {
						st.Gap = uiPt(trailingMetaGap)
					}
					return st
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction: core.Column,
							FlexGrow:  1,
							MinWidth:  core.Pt(0),
						},
						Children: []core.Node{linkPreviewNode},
					},
					core.Show{
						When: showLinkPreviewTrailingMeta,
						Then: func(tcx *core.Scope) core.Node {
							return buildTrailingMeta(tcx, linkPreviewMetaMode)
						},
					},
				},
			}
		},
	}

	buildReactionMeta := func(cx *core.Scope) core.Node { return buildTrailingMeta(cx, nil) }
	reactionsRow := a.messageReactionPills(row, reactions, hasReactions, showTrailingMeta, buildReactionMeta)
	var contentColumn core.Ref
	mediaWidth := func() core.Points {
		avail := availableWidth()
		if box, ok := contentColumn.ContentBox(); ok && box.Size.Width > 0 && (avail == 0 || box.Size.Width < avail) {
			return box.Size.Width
		}
		return avail
	}

	forward := a.messageForwardLabel(cx, row)
	var translationStatus, failureBar, fade core.Node
	if !row.displayOnly {
		translationStatus = a.messageTranslationStatusRow(cx, msgAt, row.translation)
		failureBar = a.messageFailureBar(msgAt)
		fade = row.fade()
	}
	thread := a.messageThreadSummary(cx, row)
	timestamp := a.messageCompactTimestamp(row)
	return core.Group{
		a.messageReply(row),
		core.View{
			OnLayout: func(b core.Bounds) {
				if !row.pool.compact && row.onHeadBodyLayout != nil {
					row.onHeadBodyLayout(b.Origin.Y)
				}
			},
			StyleFunc: func() core.Style {
				pe := row.pointerEvents()
				if !row.displayOnly && a.hasSelectedMessages() && row.selected() {
					pe = core.PointerEventsBoxNone
				}
				s := core.Style{
					Direction:     core.Row,
					AlignItems:    core.AlignStart,
					Gap:           uiPt(messageAvatarGap),
					PointerEvents: pe,
				}
				// A headerless emote head row still holds its avatar.
				if !row.pool.compact && emoteReplacesHeader(msgAt()) {
					s.MinHeight = core.Pt(uiPt(messageAvatarMarginTop + messageAvatarSize))
				}
				return s
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width:      core.Pt(uiPt(messageAvatarSize)),
						Position:   core.Relative,
						FlexShrink: core.NoShrink,
					},
					Children: []core.Node{
						timestamp,
					},
				},
				core.View{
					Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Position: core.Relative, Overflow: core.Hidden},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Gap:      uiPt(2),
								Animated: row.swipeStyle,
							},
							Children: []core.Node{
								a.messageHeader(cx, row),
								forward,
								core.View{
									StyleFunc: func() core.Style {
										mode := metaMode()
										if mode == trailingMetaBelow {
											return core.Style{
												Position:   core.Relative,
												Direction:  core.Column,
												AlignItems: core.AlignStretch,
												Gap:        uiPt(4),
											}
										}
										st := core.Style{
											Position:   core.Relative,
											Direction:  core.Row,
											AlignItems: core.AlignEnd,
										}
										if mode == trailingMetaBeside {
											st.Gap = uiPt(trailingMetaGap)
										}
										return st
									},
									Children: []core.Node{
										core.View{
											Ref: &contentColumn,
											Style: core.Style{
												Direction: core.Column,
												FlexGrow:  1,
												MinWidth:  core.Pt(0),
												Gap:       uiPt(2),
											},
											Children: []core.Node{
												a.messageBody(cx, row, mediaWidth),
												a.messageCautionsNode(cx, msgAt),
												a.messageText(cx, row, metaMode, richEndsInParagraph, trailingSpacer),
											},
										},
										trailingMeta,
									},
								},
								linkPreviewRow,
								translationStatus,
								failureBar,
								reactionsRow,
								thread,
							},
						},
						fade,
					},
				},
			},
		},
	}
}
