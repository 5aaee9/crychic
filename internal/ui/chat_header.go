// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/calls"
	"crychic/internal/state"
	"crychic/internal/theme"
)

// headerAction is a room header toolbar button. Pane actions toggle the right
// pane of the same name; jump-date, search, and translate open their own UI.
type headerAction string

const (
	headerJumpDate    headerAction = "jump_date"
	headerSearch      headerAction = "search"
	headerThreads     headerAction = "threads"
	headerMembers     headerAction = "members"
	headerAttachments headerAction = "attachments"
	headerTranslate   headerAction = "translate"
	headerCall        headerAction = "call"
)

var defaultHeaderActions = []headerAction{headerSearch, headerCall, headerTranslate, headerThreads, headerMembers, headerAttachments, headerJumpDate}

// Room header geometry shared by its styles and the fold computation.
const (
	headerPadStart            core.Points = 16
	headerPadEnd              core.Points = 12
	headerSinglePanePadEnd    core.Points = 8
	headerGap                 core.Points = 12
	headerSinglePaneGap       core.Points = 6
	headerTitlePadX           core.Points = 6
	headerSinglePaneTitlePadX core.Points = 4
	headerAvatarSize          core.Points = 32
	headerTitleGap            core.Points = 10
	headerButtonSize          core.Points = 32
	headerActionGap           core.Points = 4
	headerSubSize             core.Points = 12
	headerBadgeSize           core.Points = 12.5
	headerBadgeGap            core.Points = 6
	headerTitleMinW           core.Points = 200
	headerTitleShare                      = 0.48
	headerActionPitch                     = headerButtonSize + headerActionGap
	headerBaseChrome                      = headerPadStart + headerPadEnd + headerGap + 2*headerTitlePadX + headerAvatarSize + headerTitleGap
	headerSinglePaneBase                  = headerSinglePanePadEnd + headerSinglePaneGap + 2*headerSinglePaneTitlePadX + headerAvatarSize + headerTitleGap
	headerSinglePaneChrome                = headerBackInset + headerActionPitch + headerSinglePaneBase
)

// normalizeHeaderActions keeps the known actions of saved in their order and
// appends the ones it lacks.
func normalizeHeaderActions(saved []string) []headerAction {
	out := make([]headerAction, 0, len(defaultHeaderActions))
	for _, s := range saved {
		if act := headerAction(s); slices.Contains(defaultHeaderActions, act) && !slices.Contains(out, act) {
			out = append(out, act)
		}
	}
	for _, act := range defaultHeaderActions {
		if !slices.Contains(out, act) {
			out = append(out, act)
		}
	}
	return out
}

// moveHeaderAction returns order with act moved to the place of to.
func moveHeaderAction(order []headerAction, act, to headerAction) []headerAction {
	from, at := slices.Index(order, act), slices.Index(order, to)
	if from < 0 || at < 0 || from == at {
		return order
	}
	out := slices.Delete(slices.Clone(order), from, from+1)
	return slices.Insert(out, at, act)
}

// moveHeaderActionBefore returns order with act moved in front of to.
func moveHeaderActionBefore(order []headerAction, act, to headerAction) []headerAction {
	if act == to || !slices.Contains(order, act) || !slices.Contains(order, to) {
		return order
	}
	out := slices.DeleteFunc(slices.Clone(order), func(a headerAction) bool { return a == act })
	return slices.Insert(out, slices.Index(out, to), act)
}

// Larger touch targets consume the space between buttons first.
func headerButtonGap(cx *core.Scope) core.Points {
	return max(0, uiPt(headerActionPitch)-touchTargetSize(cx, headerButtonSize))
}

// Grow the touch target into the leading inset so the arrow stays aligned
// with the back arrows on other pages.
func (a *App) singlePaneHeaderStart(cx *core.Scope) (padding, backSlot core.Points) {
	if a.verticalBar.holdsBack() {
		return uiPt(headerBackInset), 0
	}
	size := touchTargetSize(cx, headerButtonSize)
	return max(0, (uiPt(headerBarHeight)-size)/2), size + headerButtonGap(cx)
}

// headerActionsThatFit returns how many of n actions stay in a header barW
// wide whose fixed chrome takes chromeW. Like a browser address bar, the
// title has a fixed budget, a share of the bar however long its text; the
// actions take the rest and fold from the end into an overflow menu, which
// takes a slot of its own.
func headerActionsThatFit(cx *core.Scope, n int, barW, chromeW core.Points) int {
	gap := headerButtonGap(cx)
	pitch := touchTargetSize(cx, headerButtonSize) + gap
	room := barW - chromeW - max(uiPt(headerTitleMinW), barW*headerTitleShare) + gap
	if core.Points(n)*pitch <= room {
		return n
	}
	return max(0, int(room/pitch)-1)
}

// setHeaderActions shows and saves order.
func (a *App) setHeaderActions(order []headerAction) {
	a.headerActions.Set(order)
	saved := make([]string, len(order))
	for i, act := range order {
		saved[i] = string(act)
	}
	a.prefsStore.Save(func(p *config.Preferences) { p.RoomHeaderActions = saved })
}

// headerActionKey keys the toolbar's rows by their action.
func headerActionKey(act headerAction) headerAction { return act }

func (act headerAction) icon() *core.SVG {
	switch act {
	case headerJumpDate:
		return lucide.Calendar()
	case headerSearch:
		return lucide.Search()
	case headerThreads:
		return lucide.MessagesSquare()
	case headerMembers:
		return lucide.Users()
	case headerTranslate:
		return lucide.Languages()
	case headerCall:
		return lucide.Phone()
	default:
		return lucide.Paperclip()
	}
}

func (act headerAction) label(cx *core.Scope) string { return act.labelIn(locales.For(cx)) }

func (act headerAction) labelIn(msgs locales.Messages) string {
	switch act {
	case headerJumpDate:
		return msgs.ChatJumpToDate()
	case headerSearch:
		return msgs.ChatSearchMessages()
	case headerThreads:
		return msgs.ThreadsTitle()
	case headerMembers:
		return msgs.MembersTitle()
	case headerTranslate:
		return msgs.TranslationRoomAction()
	case headerCall:
		return msgs.CallHeaderAction()
	default:
		return msgs.AttachTitle()
	}
}

func (a *App) chatHeaderBar(cx *core.Scope, currentRoom func() state.Room, enter roomEnterMotion) core.Node {
	return core.LayoutBuilder{
		TestID: "chat-header",
		Style:  core.Style{MinHeight: core.Pt(uiPt(headerBarHeight)), FlexShrink: core.NoShrink},
		Build: func(_ *core.Scope, box core.LayoutBox) core.Node {
			return core.View{
				Desktop:   windowDragHandle(cx),
				StyleFunc: a.chatHeaderStyle,
				Children: []core.Node{
					core.Show{
						When: a.hasSelectedMessages,
						Then: func(cx *core.Scope) core.Node {
							return core.Group{a.messageSelectionHeader(cx), core.Show{
								When: func() bool { return a.selection.back.Get() > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Inert: true, PointerEvents: core.PointerEventsNone,
										StyleFunc: func() core.Style {
											style := a.chatHeaderStyle()
											style.Position = core.Absolute
											style.Left = core.Pt(0)
											style.Width = core.Pct(100)
											style.Opacity = core.Alpha(a.selection.back.Get())
											return style
										},
										Children: []core.Node{a.roomHeaderContents(cx, currentRoom, enter, box.Width)},
									}
								},
							}}
						},
						Else: func(cx *core.Scope) core.Node {
							return a.roomHeaderContents(cx, currentRoom, enter, box.Width)
						},
					},
				},
			}
		},
	}
}

func (a *App) chatHeaderStyle() core.Style {
	padLeft, padRight, gap := uiPt(headerPadStart), uiPt(headerPadEnd), uiPt(headerGap)
	if a.isSinglePane() {
		padLeft, _ = a.singlePaneHeaderStart(a.rootCx)
		padRight, gap = uiPt(headerSinglePanePadEnd), uiPt(headerSinglePaneGap)
	}
	style := core.Style{
		MinHeight:   core.Pt(uiPt(headerBarHeight)),
		FlexShrink:  core.NoShrink,
		Direction:   core.Row,
		AlignItems:  core.AlignCenter,
		Padding:     core.Edges{Left: padLeft, Right: padRight},
		Gap:         gap,
		Borders:     core.Edges{Bottom: 1},
		BorderColor: core.Transparent,
	}
	if a.chatView.IsPastTop() {
		style.BorderColor = a.roles().Hairline
	}
	return style
}

func (a *App) roomHeaderContents(cx *core.Scope, currentRoom func() state.Room, enter roomEnterMotion, width func() core.Points) core.Node {
	name := func() string {
		if r := currentRoom(); r.Name != "" {
			return r.Name
		}
		return string(a.selectedRoom.Get())
	}
	return core.Group{
		core.View{
			StyleFunc: func() core.Style {
				gap := uiPt(headerTitleGap)
				if a.isSinglePane() {
					gap = headerButtonGap(cx)
				}
				return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Row, AlignItems: core.AlignCenter, Gap: gap, Animated: enter.titleStyle()}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return a.isSinglePane() && !a.verticalBar.holdsBack() },
					Then: func(cx *core.Scope) core.Node {
						return headerButton(cx, a.adwBackButton(cx, func() string { return locales.ChatBackToRooms(cx) }, func() { a.leaveChat() }))
					},
				},
				a.chatHeaderTitle(cx, currentRoom, name),
			},
		},
		a.chatHeaderActions(cx, width),
	}
}

// chatHeaderTitle is the room's avatar, name, badges and topic.
func (a *App) chatHeaderTitle(cx *core.Scope, currentRoom func() state.Room, name func() string) core.Node {
	badge := func(svg func() *core.SVG, color func(p theme.Roles) core.Color) core.Node {
		return core.Icon{
			SVG:       svg(),
			StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(headerBadgeSize), Color: color(a.roles())} },
		}
	}
	return core.View{
		LabelFunc: func() string {
			if currentRoom().IsDirect() {
				return locales.UserDetails(cx)
			}
			return locales.ChatRoomDetails(cx)
		},
		OnPress: func(core.PressEvent) {
			r := currentRoom()
			if r.ID == "" {
				return
			}
			if r.IsDirect() {
				a.openUserDetails(cx, r.DMUserID, r.ID)
				return
			}
			a.openDetails(cx, r.ID)
		},
		StyleFunc: func() core.Style {
			padX := uiPt(headerTitlePadX)
			if a.isSinglePane() {
				padX = uiPt(headerSinglePaneTitlePadX)
			}
			return core.Style{
				FlexGrow:     1,
				MinWidth:     core.Pt(0),
				MinHeight:    core.Pt(touchTargetSize(cx, headerButtonSize)),
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(headerTitleGap),
				Padding:      edgesXY(padX, uiPt(4)),
				CornerRadius: uiPt(8),
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: a.roles().Hover},
			}
		},
		Children: []core.Node{
			a.adwAvatarWithPresence(
				cx,
				func() id.UserID { return currentRoom().DMUserID },
				func() id.ContentURIString { return currentRoom().AvatarMXC },
				func() string {
					if r := currentRoom(); r.Abbr != "" {
						return r.Abbr
					}
					return "#"
				},
				func() int { return currentRoom().ColorIndex },
				uiPt(headerAvatarSize), uiPt(13),
				func() core.Color { return a.roles().View },
			),
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(headerBadgeGap)},
						Children: []core.Node{
							core.Text{
								ContentFunc:   name,
								MaxLines:      1,
								EllipsizeMode: core.EllipsizeTail,
								Style:         navigationTitleStyle(cx).Merge(core.Style{FlexShrink: core.Shrink(1)}),
							},
							core.Show{
								When: func() bool { return currentRoom().IsServerNotice() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Tooltip:  a.tooltipFunc(func() string { return locales.ChatServerNoticesRoom(cx) }),
										Children: []core.Node{badge(lucide.Megaphone, func(p theme.Roles) core.Color { return p.TextSecondary })},
									}
								},
							},
							core.Show{
								When: func() bool { return currentRoom().IsEncrypted },
								Then: func(cx *core.Scope) core.Node {
									encState := core.NewMemo(cx, func() accountTrustLevel {
										return readActiveTimeline(a, func(st *state.Store) accountTrustLevel {
											return accountEncryptionTrust(st.Account)
										})
									})
									badgeText := func() string {
										switch encState.Get() {
										case accountTrustKeyChanged:
											return locales.ChatEncryptedKeyChangedTooltip(cx)
										case accountTrustUnverified:
											return locales.ChatEncryptedUnverifiedTooltip(cx)
										default:
											return locales.ChatEncryptedTooltip(cx)
										}
									}
									return core.View{
										TestID:    "chat-header-encryption-badge",
										LabelFunc: badgeText,
										Tooltip:   a.tooltipFunc(badgeText),
										Children: []core.Node{
											core.Icon{
												SVGFunc: func() *core.SVG {
													if encState.Get() != accountTrustOK {
														return lucide.ShieldAlert()
													}
													return lucide.Lock()
												},
												StyleFunc: func() core.Style {
													p := a.roles()
													c := p.Success
													switch encState.Get() {
													case accountTrustKeyChanged:
														c = p.Danger
													case accountTrustUnverified:
														c = p.Warning
													}
													return core.Style{FontSize: uiPt(headerBadgeSize), Color: c}
												},
											},
										},
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool {
							r := currentRoom()
							return formatRoomSubtitle(matrix.TopicSubtitle(r.Topic, r.TopicHTML)) != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return a.previewTextView(
								func() textview.Document {
									r := currentRoom()
									p := a.roles()
									doc := flattenDocument(topicDocument(matrix.RoomTopic{Plain: r.Topic, HTML: r.TopicHTML}, p.View, p.TextMuted))
									if len(doc.Blocks) > 0 {
										return doc
									}
									return textview.Document{Blocks: []textview.Block{textview.Paragraph{
										Content: []textview.Inline{textview.Text{Text: formatRoomSubtitle(matrix.TopicSubtitle(r.Topic, r.TopicHTML))}},
									}}}
								},
								1,
								func() core.Style {
									return core.Style{FontSize: uiPt(headerSubSize), Color: a.roles().TextMuted}
								},
								uiPt(16),
							)
						},
					},
				},
			},
		},
	}
}

// headerToolbar is the room header toolbar. Its buttons fold from the end
// into an overflow menu as the bar narrows, and can be dragged to reorder
// them, within the bar or the menu or from one into the other.
type headerToolbar struct {
	a         *App
	cx        *core.Scope
	jump      *jumpDatePicker
	translate *roomTranslationPopover
	available *core.Memo[[]headerAction]
	shown     *core.Memo[int]
	menuOpen  *core.Signal[bool]
	// dragging is the action being dragged, and dropBefore the one a drag
	// across the overflow edge would land in front of.
	dragging   *core.Signal[headerAction]
	dropBefore *core.Signal[headerAction]
	// springOpened says the drag opened the menu, which it then closes.
	springOpened bool
}

// chatHeaderActions is the room header toolbar in a header barWidth wide.
func (a *App) chatHeaderActions(cx *core.Scope, barWidth func() core.Points) core.Node {
	t := &headerToolbar{
		a:          a,
		cx:         cx,
		jump:       a.newJumpDatePicker(cx, nil),
		translate:  a.newRoomTranslationPopover(cx),
		menuOpen:   core.NewSignal(cx, false),
		dragging:   core.NewSignal[headerAction](cx, ""),
		dropBefore: core.NewSignal[headerAction](cx, ""),
	}
	t.available = core.NewMemoFunc(cx, func() []headerAction {
		if a.isSelectedRoomPreview() {
			return nil
		}
		threads := a.threadsSupported() && !a.isSelectedRoomLeft()
		left := a.isSelectedRoomLeft()
		calls := a.callsSupported()
		return slices.DeleteFunc(slices.Clone(a.headerActions.Get()), func(act headerAction) bool {
			return act == headerThreads && !threads || act == headerCall && (left || !calls)
		})
	}, slices.Equal[[]headerAction])
	t.shown = core.NewMemo(cx, func() int {
		chrome := uiPt(headerBaseChrome)
		if a.isSinglePane() {
			padding, backSlot := a.singlePaneHeaderStart(cx)
			chrome = padding + backSlot + uiPt(headerSinglePaneBase)
		}
		return headerActionsThatFit(cx, len(t.available.Get()), barWidth(), chrome)
	})
	return dragdrop.Area{Children: []core.Node{
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: headerButtonGap(cx), FlexShrink: core.NoShrink}
			},
			Children: []core.Node{
				core.Each(t.visible, headerActionKey, func(cx *core.Scope, item func() headerAction, _ func() int) core.Node {
					return t.slot(cx, core.Untracked(cx, item), false)
				}),
				core.Show{
					When: func() bool { return len(t.folded()) > 0 },
					Then: t.overflow,
				},
			},
		},
	}}
}

func (t *headerToolbar) visible() []headerAction { return t.available.Get()[:t.shown.Get()] }
func (t *headerToolbar) folded() []headerAction  { return t.available.Get()[t.shown.Get():] }

func (t *headerToolbar) inMenu(act headerAction) bool {
	return slices.Index(t.available.Get(), act) >= t.shown.Get()
}

func (t *headerToolbar) move(act, to headerAction) {
	prev := t.a.headerActions.Get()
	next := moveHeaderAction(prev, act, to)
	if !slices.Equal(prev, next) {
		t.a.headerActions.Set(next)
		mobile.PlayHaptic(t.cx, mobile.HapticSelection)
	}
}

// dropAcross lands act, dropped across the overflow edge, in front of to,
// where the line showed. From the bar, the first folded action rises to
// fill its place, so dropped on that one it goes just after it, first in
// the menu.
func (t *headerToolbar) dropAcross(act, to headerAction) {
	order := t.a.headerActions.Get()
	if !t.inMenu(act) && to == t.folded()[0] {
		t.a.headerActions.Set(moveHeaderAction(order, act, to))
		return
	}
	t.a.headerActions.Set(moveHeaderActionBefore(order, act, to))
}

// moveToEdge moves act to the start of the bar or the end of the menu.
func (t *headerToolbar) moveToEdge(act headerAction, end bool) {
	order := t.a.headerActions.Get()
	to := order[0]
	if end {
		to = order[len(order)-1]
	}
	t.a.setHeaderActions(moveHeaderAction(order, act, to))
}

// endDrag saves the order a drag left, and closes the menu when the drag
// opened it or moved an action across the overflow edge. A drop that moves
// its source disposes it before its OnEnd, so the drop ends the drag too.
func (t *headerToolbar) endDrag(crossed bool) {
	if t.dragging.Get() == "" {
		return
	}
	t.dragging.Set("")
	t.dropBefore.Set("")
	if crossed || t.springOpened {
		t.springOpened = false
		t.menuOpen.Set(false)
	}
	t.a.setHeaderActions(t.a.headerActions.Get())
}

// target makes view take dragged actions for to. Within the bar or the
// menu the dragged action takes to's place at once; across the overflow
// edge it moves on the drop, as it remounts there, with a line marking
// where it lands.
func (t *headerToolbar) target(to headerAction, view core.View) core.Node {
	return dragdrop.Target{
		View:   view,
		Accept: func(data any) bool { _, ok := data.(headerAction); return ok },
		OnEnter: func(e dragdrop.Event) {
			act, ok := e.Data.(headerAction)
			if !ok {
				return
			}
			switch {
			case act == to:
			case t.inMenu(act) == t.inMenu(to):
				t.move(act, to)
			default:
				if t.dropBefore.GetUntracked() != to {
					t.dropBefore.Set(to)
					mobile.PlayHaptic(t.cx, mobile.HapticSelection)
				}
			}
		},
		OnLeave: func(dragdrop.Event) {
			if t.dropBefore.Get() == to {
				t.dropBefore.Set("")
			}
		},
		OnDrop: func(e dragdrop.Event) {
			crossed := t.dropBefore.Get() == to
			if crossed {
				if act, ok := e.Data.(headerAction); ok {
					t.dropAcross(act, to)
				}
			}
			t.endDrag(crossed)
		},
	}
}

// Size the press owner itself, including popover triggers. A wider drag
// wrapper alone would leave the outside of the slot unresponsive.
func headerButton(cx *core.Scope, node core.Node) core.Node {
	switch b := node.(type) {
	case core.View:
		b.HitSlop = core.Edges{}
		b.StyleFunc = squareTouchStyle(cx, headerButtonSize, b.StyleFunc)
		return b
	case base.Popover:
		b.StyleFunc = squareTouchStyle(cx, headerButtonSize, b.StyleFunc)
		return b
	default:
		panic("unexpected chat header button")
	}
}

// slot is act's button in the bar, or its item in the overflow menu.
func (t *headerToolbar) slot(cx *core.Scope, act headerAction, inMenu bool) core.Node {
	a := t.a
	var content core.Node
	switch {
	case inMenu:
		content = t.menuItem(cx, act)
	case act == headerJumpDate:
		content = a.jumpDateButton(cx, t.jump)
	case act == headerSearch:
		content = a.adwIconButtonFunc(cx, func() *core.SVG { return act.icon() }, func() string { return act.label(cx) },
			nil,
			func() { a.openRoomMessageSearch(a.selectedRoom.Get()) })
	case act == headerTranslate:
		content = a.roomTranslationButton(cx, t.translate)
	case act == headerCall:
		btn := a.adwIconButtonFunc(cx, func() *core.SVG { return act.icon() }, func() string { return a.callActionLabel(cx) },
			func() bool { return a.inCallHere(a.selectedRoom.Get()) },
			func() { a.handleHeaderCallAction(cx, a.selectedRoom.Get()) })
		btn.TestID = "chat-header-call"
		content = btn
	default:
		pane := string(act)
		content = a.adwIconButtonFunc(cx, func() *core.SVG { return act.icon() }, func() string { return act.label(cx) },
			func() bool { return a.isRightPaneActive(pane) },
			func() { a.toggleRightPane(pane) })
	}
	if !inMenu {
		content = headerButton(cx, content)
		if act == headerThreads {
			content = a.withThreadsUnreadDot(content)
		}
	}
	menuItems := []core.Node{
		a.adwContextMenuItemFunc(lucide.ArrowLeftToLine, func() string { return locales.ChatHeaderMoveToStart(cx) }, func() { t.moveToEdge(act, false) }),
		a.adwContextMenuItemFunc(lucide.ArrowRightToLine, func() string { return locales.ChatHeaderMoveToEnd(cx) }, func() { t.moveToEdge(act, true) }),
	}
	if act == headerCall {
		menuItems = append([]core.Node{
			core.Show{
				When: func() bool { return !a.inCallHere(a.selectedRoom.Get()) },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						a.adwContextMenuItemFunc(lucide.Server, func() string { return locales.CallRouteServer(cx) }, func() {
							a.startCallWithRoute(cx, a.selectedRoom.Get(), calls.CallRouteServer)
						}),
						a.adwContextMenuItemFunc(lucide.Globe, func() string { return locales.CallRouteDirect(cx) }, func() {
							a.startCallWithRoute(cx, a.selectedRoom.Get(), calls.CallRouteDirect)
						}),
						a.adwContextMenuItemFunc(lucide.Shield, func() string { return locales.CallRouteRelayed(cx) }, func() {
							a.startCallWithRoute(cx, a.selectedRoom.Get(), calls.CallRouteRelayed)
						}),
						a.adwContextMenuSeparator(),
					}
				},
			},
		}, menuItems...)
	}
	itemMenuOpen := core.NewSignal(cx, false)
	itemMenu := a.adwContextMenu(core.Style{}, func(open bool, _ base.Reason) {
		itemMenuOpen.Set(open)
	}, content, menuItems...)
	itemMenu.Open = itemMenuOpen.Get
	return t.target(act, core.View{Children: []core.Node{
		dragdrop.Source{
			Activation: dragActivation(cx),
			View: core.View{
				DelayLongPress: touchDragHoldDelay,
				StyleFunc: func() core.Style {
					if t.dragging.Get() == act {
						return core.Style{Opacity: core.Alpha(0.35)}
					}
					return core.Style{}
				},
				// While a drag runs, the buttons it passes over show no hover.
				Children: []core.Node{core.View{
					StyleFunc: func() core.Style {
						if t.dragging.Get() != "" {
							return core.Style{PointerEvents: core.PointerEventsNone}
						}
						return core.Style{}
					},
					Children: []core.Node{itemMenu},
				}},
			},
			Data:    func() any { return act },
			Preview: func(any) core.Node { return a.headerActionPreview(cx, act) },
			OnStart: func(any) {
				itemMenuOpen.Set(false)
				t.dragging.Set(act)
			},
			OnEnd: func(dragdrop.Result) { t.endDrag(false) },
		},
		t.dropLine(act, inMenu),
	}})
}

// dropLine marks the leading edge of act's slot while a drag across the
// overflow edge would land there.
func (t *headerToolbar) dropLine(act headerAction, inMenu bool) core.Node {
	return core.Show{
		When: func() bool { return t.dropBefore.Get() == act },
		Then: func(*core.Scope) core.Node {
			return core.View{StyleFunc: func() core.Style {
				s := core.Style{Position: core.Absolute, CornerRadius: 1, Background: t.a.roles().Accent, PointerEvents: core.PointerEventsNone}
				if inMenu {
					s.Left, s.Right, s.Top, s.Height = core.Pt(uiPt(6)), core.Pt(uiPt(6)), core.Pt(uiPt(-2)), core.Pt(uiPt(2))
				} else {
					left := max(uiPt(-3), -headerButtonGap(t.cx))
					s.Top, s.Bottom, s.Left, s.Width = core.Pt(uiPt(4)), core.Pt(uiPt(4)), core.Pt(left), core.Pt(uiPt(2))
				}
				return s
			}}
		},
	}
}

// headerActionPreview is the button that follows the pointer in a drag.
func (a *App) headerActionPreview(cx *core.Scope, act headerAction) core.Node {
	edge := core.Pt(touchTargetSize(cx, headerButtonSize))
	return core.View{
		TestID: "chat-header-drag-preview",
		Style: core.Style{
			Width:          edge,
			Height:         edge,
			CornerRadius:   uiPt(7),
			Background:     theme.ColorFill,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{core.Icon{
			SVG:   act.icon(),
			Style: core.Style{FontSize: uiPt(16), Color: theme.ColorText},
		}},
	}
}

func (t *headerToolbar) menuItem(cx *core.Scope, act headerAction) core.Node {
	a := t.a
	icon := func() *core.SVG { return act.icon() }
	text := func() string { return act.label(cx) }
	if act == headerJumpDate {
		return a.adwContextMenuItemFunc(icon, text, func() { t.jump.SetOpen(true, base.DateValue{}) })
	}
	if act == headerSearch {
		return a.adwContextMenuItemFunc(icon, text, func() { a.openRoomMessageSearch(a.selectedRoom.Get()) })
	}
	if act == headerCall {
		return a.adwContextMenuItemFunc(icon, func() string { return a.callActionLabel(cx) }, func() { a.handleHeaderCallAction(cx, a.selectedRoom.Get()) })
	}
	if act == headerTranslate {
		return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemCheckbox, icon, text,
			func() bool { return a.isRoomTranslationActive(a.selectedRoom.Get()) },
			func() { t.translate.SetOpen(true) })
	}
	pane := string(act)
	return a.adwContextMenuCheckedItemFunc(core.RoleMenuItemCheckbox, icon, text,
		func() bool { return a.isRightPaneActive(pane) },
		func() { a.toggleRightPane(pane) })
}

// overflow is the menu of folded actions. It stays highlighted while a
// pane it opens is shown, anchors the jump-to-date picker when that action
// is folded, and opens when a bar action is dragged onto it.
func (t *headerToolbar) overflow(cx *core.Scope) core.Node {
	a := t.a
	label := func() string { return locales.ChatMoreActions(cx) }
	active := func() bool {
		return t.menuOpen.Get() || t.jump.open.Get() || t.translate.open.Get() || slices.ContainsFunc(t.folded(), func(act headerAction) bool {
			if act == headerTranslate {
				return a.isRoomTranslationActive(a.selectedRoom.Get())
			}
			return act != headerJumpDate && act != headerSearch && a.isRightPaneActive(string(act))
		})
	}
	trigger := core.View{
		Tooltip: a.tooltipFunc(label),
		StyleFunc: func() core.Style {
			p := a.roles()
			bg := core.Transparent
			if active() {
				bg = p.Active
			}
			edge := core.Pt(touchTargetSize(cx, headerButtonSize))
			return core.Style{
				Width:          edge,
				Height:         edge,
				CornerRadius:   uiPt(7),
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          t.hover(p),
			}
		},
		Children: []core.Node{core.Icon{
			SVG: lucide.EllipsisVertical(),
			StyleFunc: func() core.Style {
				p := a.roles()
				c := p.TextSecondary
				if active() {
					c = p.Text
				}
				return core.Style{FontSize: uiPt(16), Color: c}
			},
		}},
	}
	menu := a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, "chat-header-more", a.withUnreadDot(trigger, func() state.UnreadCounts {
		if !slices.Contains(t.folded(), headerThreads) {
			return state.UnreadCounts{}
		}
		return a.selectedRoomThreadsUnread()
	}),
		core.Each(t.folded, headerActionKey, func(cx *core.Scope, item func() headerAction, _ func() int) core.Node {
			return t.slot(cx, core.Untracked(cx, item), true)
		}))
	menu.Open = t.menuOpen.Get
	menu.OnOpenChange = func(open bool, _ base.Reason) { t.menuOpen.Set(open) }
	return dragdrop.Target{
		View: core.View{Children: []core.Node{
			menu,
			core.Show{
				When: func() bool { return slices.Contains(t.folded(), headerJumpDate) },
				Then: func(cx *core.Scope) core.Node { return a.jumpDateAnchor(cx, t.jump) },
			},
			core.Show{
				When: func() bool { return slices.Contains(t.folded(), headerTranslate) },
				Then: func(cx *core.Scope) core.Node { return a.roomTranslationAnchor(cx, t.translate) },
			},
		}},
		Accept: func(data any) bool { act, ok := data.(headerAction); return ok && !t.inMenu(act) },
		OnEnter: func(dragdrop.Event) {
			if !t.menuOpen.Get() {
				t.springOpened = true
				t.menuOpen.Set(true)
			}
		},
		// Dropped on the button, an action goes first in the menu.
		OnDrop: func(e dragdrop.Event) {
			if folded := t.folded(); len(folded) > 0 {
				if act, ok := e.Data.(headerAction); ok {
					t.dropAcross(act, folded[0])
				}
			}
			t.endDrag(true)
		},
	}
}

// hover is the overflow button's hover style, none while a drag passes over.
func (t *headerToolbar) hover(p theme.Roles) *core.Style {
	if t.dragging.Get() != "" {
		return nil
	}
	return &core.Style{Background: p.Hover}
}
