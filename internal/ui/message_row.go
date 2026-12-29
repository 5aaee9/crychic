// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/translation"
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

func (row *messageRowContent) activeReplacement() (messageTranslation, bool) {
	if row.replacement != nil {
		if cur, ok := row.replacement(); ok && !cur.Hidden {
			return cur, true
		}
	}
	return messageTranslation{}, false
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
	msgAt := row.message
	row.translation = a.bindRowTranslation(cx, msgAt)
	row.replacement = func() (messageTranslation, bool) {
		if a.translationPrefs == nil || !a.translationPrefs.Get().Enabled || a.translationDisplayMode() != config.TranslationDisplayReplace {
			return messageTranslation{}, false
		}
		m := msgAt()
		if m == nil || m.IsIgnored || m.IsRedacted || m.DecryptionError != "" || m.IsPending || !showMessageBodyText(m) {
			return messageTranslation{}, false
		}
		cur := row.translation()
		if cur.Loading || cur.Err != nil || cur.Text == "" || !translationMatches(cur, m, a.translationLanguages(cx, m)) {
			return messageTranslation{}, false
		}
		return cur, true
	}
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
	msgAt, snapAt, rowBoxLayout := row.message, row.snapshot, row.box
	stickerDetailsSig := core.NewSignal[*matrix.ReactionDetails](cx, nil)
	getStickerDetails := func() matrix.ReactionDetails {
		if d := stickerDetailsSig.Get(); d != nil {
			return *d
		}
		return matrix.ReactionDetails{}
	}
	refreshStickerDetails := func() {
		m := msgAt()
		if m == nil || !m.IsSticker || m.MediaMXC == "" {
			stickerDetailsSig.Set(nil)
			return
		}
		if a.reactionDetailsFn != nil {
			d := a.reactionDetailsFn(m.RoomID, m.EventID, string(m.MediaMXC))
			stickerDetailsSig.Set(&d)
			return
		}
		if a.matrix != nil {
			d := a.matrix.GetStickerEventDetails(context.Background(), m.RoomID, m.EventID, m.MediaMXC)
			stickerDetailsSig.Set(&d)
		}
	}
	swipe := newHorizontalSwipe(cx, horizontalSwipeConfig{
		CanSwipeLeft: func() bool {
			m := msgAt()
			return m != nil && m.EventID != "" && !a.hasSelectedMessagesUntracked() && a.canComposeIn(m.RoomID)
		},
		OnBegin: a.noteInput,
		OnCommitLeft: func() {
			m := msgAt()
			if m == nil || m.EventID == "" {
				return
			}
			cs := a.composerForMessage(m)
			if row.inThread {
				cs = a.threadComposer
			}
			a.startReplyToMessage(cs, m)
		},
	})
	rowHovered := core.NewSignal(cx, false)
	swipeLeftFade := func() core.Node {
		return core.Show{
			When: func() bool { return swipe.Progress.Get() > 0 },
			Then: func(*core.Scope) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.roles()
						bg := p.View
						if m := msgAt(); m != nil && m.EventID != "" && a.highlightedEvent != nil && a.highlightedEvent.Get() == m.EventID {
							bg = p.Active.Over(bg)
						}
						if rowHovered.Get() {
							bg = p.Hover.Over(bg)
						}
						return core.Style{
							Position:      core.Absolute,
							Top:           core.Pt(0),
							Bottom:        core.Pt(0),
							Left:          core.Pt(0),
							Width:         core.Pt(uiPt(28)),
							PointerEvents: core.PointerEventsNone,
							Opacity:       core.Alpha(clamp01(swipe.Progress.Get() * 3)),
							Gradients: []core.Gradient{{
								Angle: 90,
								Stops: []core.ColorStop{
									{Color: bg, At: core.Pct(0)},
									{Color: bg.Faded(0.75), At: core.Pct(35)},
									{Color: core.Transparent, At: core.Pct(100)},
								},
							}},
						}
					},
				}
			},
		}
	}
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
	// hoveredLink is the link under the pointer, which the context menu
	// snapshots as it opens, as the pointer leaves the link for the menu.
	hoveredLink := core.NewSignal(cx, "")
	menuLink := core.NewSignal(cx, "")
	// Snapshot the selection when the context menu opens because
	// left-clicking a MenuItem clears the active text selection
	// on mouse-down before MenuItem.OnSelect runs on mouse-up.
	menuSelection := core.NewSignal(cx, "")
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
	row.hovered = rowHovered.Get
	row.swipeStyle = &core.AnimatedStyle{TranslateX: swipe.TranslateX}
	row.fade = swipeLeftFade
	row.bodyRef, row.senderRef = bodySelectionRef, senderSelectionRef
	row.onSelection = updateTextSelectionFor
	row.hoveredLink = hoveredLink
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
			if isMsgSelected() {
				bg = messageSelectedBG(p)
				hoverBG = messageSelectedHoverBG(p)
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
			style.Transition = motionTransitionBg()
			return style
		},
		Children: []core.Node{
			a.messageContents(cx, row),
			core.Show{
				When: isMsgSelected,
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID:        "message-selection-indicator",
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							box := rowBoxLayout()
							left := uiPt(core.Points(4))
							if box.padL < uiPt(16) {
								left = uiPt(3)
							}
							return core.Style{
								Position:     core.Absolute,
								Top:          core.Pt(uiPt(4)),
								Bottom:       core.Pt(uiPt(4)),
								Left:         core.Pt(left),
								Width:        core.Pt(uiPt(4)),
								CornerRadius: uiPt(999),
								Background:   a.roles().Accent,
							}
						},
					}
				},
			},
			core.Show{
				When: func() bool { return swipe.Progress.Get() > 0 },
				Then: func(*core.Scope) core.Node {
					return core.View{
						TestID: "message-swipe-reply-indicator",
						StyleFunc: func() core.Style {
							box := rowBoxLayout()
							return core.Style{
								Position:       core.Absolute,
								Top:            core.Pt(0),
								Bottom:         core.Pt(0),
								Right:          core.Pt(box.padR),
								JustifyContent: core.JustifyCenter,
								AlignItems:     core.AlignCenter,
								PointerEvents:  core.PointerEventsNone,
							}
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									p := a.roles()
									prog := swipe.Progress.Get()
									armed := swipe.Armed.Get()
									bg := p.Fill
									scale := float32(0.7 + 0.3*prog)
									if armed {
										bg = p.Accent
										scale = 1.08
									}
									return core.Style{
										Width:          core.Pt(uiPt(28)),
										Height:         core.Pt(uiPt(28)),
										CornerRadius:   uiPt(999),
										Background:     bg,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										Opacity:        core.Alpha(prog),
										Transform:      core.Transform{Scale: scale},
										Transition:     motionTransitionSwipeIndicator(),
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Reply(),
										StyleFunc: func() core.Style {
											p := a.roles()
											c := p.TextSecondary
											if swipe.Armed.Get() {
												c = p.OnAccent
											}
											return core.Style{FontSize: uiPt(14), Color: c}
										},
									},
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					return !isMobilePlatform(cx) && a.hasSelectedMessages() && isMsgSelected() && selectedText.Get() != "" && selectionBounds.Get().Size.Height > 0
				},
				Then: func(barCx *core.Scope) core.Node {
					return core.Overlay{
						TestID:       "message-text-selection-bar",
						AnchorBounds: selectionBounds.Get,
						Placement:    core.PlaceTop,
						Align:        core.AlignCenter,
						Offset:       uiPt(8),
						Margin:       uiPt(8),
						Style: core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(2),
							Padding:      edgesXY(uiPt(4), uiPt(4)),
							CornerRadius: uiPt(10),
							Background:   theme.ColorPopover,
							BorderWidth:  1,
							BorderColor:  theme.ColorBorder,
							Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: theme.ColorShadow}},
						},
						Children: []core.Node{
							core.View{
								TestID:  "message-text-selection-copy",
								NoFocus: true,
								OnPress: func(core.PressEvent) {
									if txt := selectedText.GetUntracked(); txt != "" {
										barCx.SetClipboard(txt)
										barCx.ClearTextSelection()
										a.showToast(locales.MsgCopied(barCx))
									}
								},
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(6),
									Padding:      edgesXY(uiPt(10), uiPt(6)),
									CornerRadius: uiPt(7),
									Background:   core.Transparent,
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: theme.ColorHover},
									Active:       &core.Style{Background: theme.ColorActive},
								},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.Copy(),
										Style: core.Style{FontSize: uiPt(14), Color: theme.ColorText},
									},
									core.Text{
										ContentFunc: func() string { return locales.InputMenuCopy(barCx) },
										Style:       core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: theme.ColorText},
									},
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return a.hasSelectedMessages() && !isMsgSelected() },
				Then: func(ovCx *core.Scope) core.Node {
					// dragged is whether this press started a drag, which toggled
					// the message as it went down; a press that did not (the
					// timeline was scrolling itself) toggles it as it completes.
					dragged := false
					return core.View{
						OnPressDown: func(e core.PressEvent) {
							dragged = false
							if e.Pointer != core.PointerTouch && !isMobilePlatform(ovCx) {
								if m := msgAt(); m != nil && m.EventID != "" {
									dragged = a.beginSelectionDrag(m.RoomID, m.EventID)
								}
							}
						},
						OnPress: func(core.PressEvent) {
							if !dragged {
								if m := msgAt(); m != nil && m.EventID != "" {
									a.toggleMessageSelection(m.EventID)
								}
							}
							dragged = false
						},
						OnMouseEnter: rowMouseEnter,
						Style: core.Style{
							Position: core.Absolute,
							Top:      core.Pt(0),
							Right:    core.Pt(0),
							Bottom:   core.Pt(0),
							Left:     core.Pt(0),
							Cursor:   core.CursorPointer,
						},
					}
				},
			},
		},
	}

	swipe.Apply(&rowView)

	return a.adwUnifiedMessageContextMenu(
		cx,
		core.Style{Width: core.Pct(100)},
		func(open bool, _ base.Reason) {
			contextMenuOpen.Set(open)
			if open {
				menuSelection.Set(selectedText.Get())
				menuLink.Set(hoveredLink.Get())
				refreshStickerDetails()
			}
		},
		rowView,
		messageMenuTarget{
			Kind:     messageMenuAuto,
			Message:  msgAt,
			InThread: row.inThread,
			SelectedText: func() string {
				if sel := menuSelection.Get(); sel != "" {
					return sel
				}
				return selectedText.Get()
			},
			HoveredLink:       menuLink.Get,
			ActiveReplacement: row.activeReplacement,
			StickerDetails:    getStickerDetails,
			NoLongPress:       true,
			OpenAt:            &openMenuAt,
		},
	)
}

func (a *App) messageHeader(cx *core.Scope, row *messageRowContent) core.Node {
	if row.pool.compact {
		return nil
	}
	msgAt := row.message
	senderIDFn := func() id.UserID {
		if m := msgAt(); m != nil {
			return m.Sender
		}
		return ""
	}
	msgRoomIDFn := func() id.RoomID {
		if m := msgAt(); m != nil {
			return m.RoomID
		}
		return ""
	}
	senderPowerLevel := a.rowSenderPowerLevel(cx, msgAt)
	return core.Show{
		When: func() bool { return !emoteReplacesHeader(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			var sender core.Node = core.Text{
				ContentFunc: func() string {
					if m := msgAt(); m != nil {
						return m.DisplayAccount().DisplayName()
					}
					return ""
				},
				MaxLines:      1,
				EllipsizeMode: core.EllipsizeTail,
				StyleFunc: func() core.Style {
					idx := 0
					if m := msgAt(); m != nil {
						idx = m.DisplayAccount().ColorIndex()
					}
					return core.Style{
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						FontSize:   a.chatTextPt(uiPt(14)),
						FontWeight: core.FontWeightBold,
						Color:      a.roles().IdentityColor(idx),
					}
				},
			}
			if !row.displayOnly {
				senderLabel := sender
				sender = core.Show{
					When: a.hasSelectedMessages,
					Then: func(selCx *core.Scope) core.Node {
						return core.View{
							Ref:             row.senderRef,
							Selectable:      true,
							OnTextSelection: row.onSelection(row.senderRef),
							Style: core.Style{
								FlexShrink: core.Shrink(1),
								MinWidth:   core.Pt(0),
								MaxWidth:   core.Pct(100),
							},
							Children: []core.Node{
								core.Text{
									TestID: "message-sender-selectable",
									ContentFunc: func() string {
										if m := msgAt(); m != nil {
											return m.DisplayAccount().DisplayName()
										}
										return ""
									},
									MaxLines:      1,
									EllipsizeMode: core.EllipsizeTail,
									Selectable:    core.SelectableOn,
									StyleFunc: func() core.Style {
										idx := 0
										if m := msgAt(); m != nil {
											idx = m.DisplayAccount().ColorIndex()
										}
										return core.Style{
											FlexShrink:     core.Shrink(1),
											MinWidth:       core.Pt(0),
											FontSize:       a.chatTextPt(uiPt(14)),
											FontWeight:     core.FontWeightBold,
											Color:          a.roles().IdentityColor(idx),
											SelectionColor: a.roles().Selection,
										}
									},
								},
							},
						}
					},
					Else: func(cx *core.Scope) core.Node {
						return a.adwUserContextMenu(
							cx,
							core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
							senderIDFn,
							msgRoomIDFn,
							core.View{
								LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
								OnPress: func(core.PressEvent) {
									if m := msgAt(); m != nil && m.Sender != "" {
										a.openUserDetails(cx, m.Sender, m.RoomID)
									}
								},
								Style: core.Style{
									FlexShrink:   core.Shrink(1),
									MinWidth:     core.Pt(0),
									MaxWidth:     core.Pct(100),
									CornerRadius: uiPt(4),
									Hover:        &core.Style{Opacity: core.Alpha(0.82)},
								},
								Children: []core.Node{
									senderLabel,
								},
							},
						)
					},
				}
			}
			return core.View{
				StyleFunc: func() core.Style {
					pe := row.pointerEvents()
					if !row.displayOnly && a.hasSelectedMessages() && row.selected() {
						pe = core.PointerEventsBoxNone
					}
					return core.Style{
						Direction:     core.Row,
						AlignItems:    core.AlignBaseline,
						Gap:           uiPt(8),
						PointerEvents: pe,
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        uiPt(5),
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
						},
						Children: []core.Node{
							sender,
							core.Show{
								When: func() bool {
									m := msgAt()
									if m == nil || m.PerMessageProfile == nil || m.DisplayName() == "" {
										return false
									}
									return m.DisplayName() != m.DisplayAccount().DisplayName()
								},
								Then: func(*core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return "|" },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{FlexShrink: core.NoShrink, FontSize: a.chatTextPt(uiPt(11.5)), Color: a.roles().TextSubtle}
												},
											},
											core.Text{
												ContentFunc: func() string {
													if m := msgAt(); m != nil {
														return m.DisplayName()
													}
													return ""
												},
												MaxLines:      1,
												EllipsizeMode: core.EllipsizeTail,
												StyleFunc: func() core.Style {
													idx := 0
													if m := msgAt(); m != nil {
														idx = m.ColorIndex()
													}
													return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontSize: a.chatTextPt(uiPt(11.5)), FontWeight: core.FontWeightMedium, Color: a.roles().IdentityColor(idx)}
												},
											},
										},
									}
								},
							},
							a.adwRoleShieldBadge(cx, senderPowerLevel.Get),
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Direction:     core.Row,
								AlignItems:    core.AlignBaseline,
								Gap:           uiPt(8),
								AutoMargin:    core.SideLeft,
								FlexShrink:    core.NoShrink,
								PointerEvents: row.pointerEvents(),
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil {
										return locales.TimeShort(cx, m.Timestamp.Local())
									}
									return ""
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexShrink: core.NoShrink,
										FontSize:   a.chatTextPt(uiPt(11.5)),
										Color:      a.roles().TextSubtle,
									}
								},
							},
							a.messageBadges(cx, row, false),
						},
					},
				},
			}
		},
	}
}

func (row *messageRowContent) usesRichBody(m *state.Message) bool {
	if cur, ok := row.activeReplacement(); ok {
		return isEmoteMessage(m) || cur.Format == translation.TextHTML || plainTextHasLink(cur.Text)
	}
	switch row.pool.kind {
	case chatRowPoolPlainText:
		return false
	case chatRowPoolRichText:
		return true
	default:
		return m != nil && !m.IsIgnored && usesRichMessageBody(m)
	}
}

func (a *App) messageContents(cx *core.Scope, row *messageRowContent) core.Node {
	msgAt, snapAt, availableWidth := row.message, row.snapshot, row.availableWidth
	threadAt := func() *state.ThreadSummary { return snapAt().Thread }
	threadUnreadAt := func() state.UnreadCounts { return snapAt().ThreadUnread }
	var reactions func() []state.Reaction
	if row.displayOnly {
		reactions = func() []state.Reaction { return msgAt().Reactions }
	} else {
		reactions = a.rowReactions(cx, msgAt).Get
	}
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
	var linkPreviewNode core.Node
	var linkPreviewVisible func() bool
	if row.displayOnly {
		previewAt := func() *state.LinkPreview { return linkPreviewOf(msgAt()) }
		linkPreviewVisible = func() bool { return previewAt() != nil && !hidesLinkPreview(msgAt()) }
		if linkPreviewVisible() {
			linkPreviewNode = core.View{
				Style:    core.Style{Direction: core.Row, Gap: uiPt(10), Padding: edgesXY(uiPt(8), a.chatTextPt(uiPt(7))), Background: theme.ColorCard, CornerRadius: uiPt(10)},
				Children: a.linkPreviewSummary(previewAt, func() bool { return a.mediaShown(msgAt()) }, a.chatTextPt),
			}
		}
	} else {
		linkPreviewNode, linkPreviewVisible = a.linkPreviewCard(cx, msgAt)
	}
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
		receiptsRow := a.inlineReadReceipts(tcx, msgAt)
		if !row.displayOnly {
			receiptsRow = a.readReceiptsPopover(tcx, msgAt, receiptsRow)
		}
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
	var thread, translationStatus, failureBar, fade, forward, timestamp core.Node
	if row.displayOnly {
		if t := threadAt(); t != nil {
			thread = core.Text{Content: threadReplyCountText(cx, t), Style: core.Style{FontSize: a.chatTextPt(uiPt(12)), Color: theme.ColorTextMuted}}
		}
		if m := msgAt(); m != nil && m.Forward != nil {
			label := locales.MsgForwardedMessage(cx)
			if m.Forward.Sender != "" {
				name := m.Forward.SenderName
				if name == "" {
					name = string(m.Forward.Sender)
				}
				label = locales.MsgForwardedFrom(cx, name)
			}
			forward = core.Text{Content: label, Style: core.Style{FontSize: a.chatTextPt(uiPt(12.5)), Color: theme.ColorTextMuted}}
		}
	} else {
		forward = a.forwardAttribution(msgAt)
		translationStatus = a.messageTranslationStatusRow(cx, msgAt, row.translation)
		failureBar = a.messageFailureBar(msgAt)
		thread = a.threadSummaryRow(cx, threadAt, threadUnreadAt, msgAt)
		fade = row.fade()
		if row.pool.compact {
			timestamp = core.Show{
				When: func() bool {
					m := msgAt()
					return row.hovered() && !a.hasSelectedMessages() && m != nil && !m.Timestamp.IsZero()
				},
				Then: func(tsCx *core.Scope) core.Node {
					return core.View{
						PointerEvents: core.PointerEventsNone,
						StyleFunc: func() core.Style {
							box := row.box()
							return core.Style{
								Position:       core.Absolute,
								Top:            core.Pt(0),
								Right:          core.Pt(0),
								Width:          core.Pt(uiPt(messageAvatarSize) + box.padL - uiPt(4)),
								Height:         core.Pt(a.chatTextPt(uiPt(21))),
								AlignItems:     core.AlignEnd,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil && !m.Timestamp.IsZero() {
										return locales.TimeShort(tsCx, m.Timestamp.Local())
									}
									return ""
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:    min(a.chatTextPt(uiPt(10.5)), uiPt(12)),
										FontVariant: core.FontTabularNums,
										Color:       a.roles().TextSubtle,
										TextAlign:   core.TextAlignRight,
									}
								},
							},
						},
					}
				},
			}
		}
	}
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

func (a *App) messageReactionPills(row *messageRowContent, reactions func() []state.Reaction, hasReactions, showTrailingMeta func() bool, buildReactionMeta func(*core.Scope) core.Node) core.Node {
	msgAt := row.message
	const (
		customReactionMaxEdge = 64
		reactionPillMaxWidth  = core.Points(180)
	)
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
										return !row.displayOnly && m != nil && a.messageOpRunning(reactionOp(m.EventID, item().Key))
									},
									Then: func(*core.Scope) core.Node {
										return nsui.Spinner{Size: uiPt(10), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().TextSecondary }}
									},
									Else: func(*core.Scope) core.Node { return reactionCount },
								},
							},
						}
						if row.displayOnly {
							pill.OnPress = nil
							return pill
						}
						return a.adwReactionPillContextMenu(cx, pill, msgAt, item)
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
