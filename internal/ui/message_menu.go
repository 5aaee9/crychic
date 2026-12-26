// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strconv"
	"time"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

// messageReactionMenuBar renders the 2x5 quick-reaction grid at the top of a
// message right-click menu (9 most recent reactions — including custom mxc://
// and freeform reactions — plus a circular "..." button that swaps the menu
// in place into the full emoji & custom reaction picker).
func (a *App) messageReactionMenuBar(
	cx *core.Scope,
	msgAt func() *state.Message,
	reactWith func(key string),
	openMore func(),
) core.Node {
	const (
		quickTileSize  = core.Points(30)
		quickEmojiEdge = core.Points(20)
	)
	keysMemo := core.NewMemoFunc(cx, a.quickReactionKeys, slices.Equal)

	emojiBtn := func(slot int) core.Node {
		keyAt := func() string {
			ks := keysMemo.Get()
			if slot < len(ks) {
				return ks[slot]
			}
			return ""
		}
		isCustom := func() bool { return isMXCReactionKey(keyAt()) }
		customImg := a.trackMedia(cx, func() media.Ref {
			k := keyAt()
			if !isMXCReactionKey(k) {
				return media.Ref{}
			}
			return media.Ref{MXC: id.ContentURIString(k), Use: media.Emoji, Size: customEmojiThumbMaxEdge}
		}, nil)
		return base.MenuItem{
			LabelFunc: func() string { return locales.ReactionReactEmoji(cx, keyAt()) },
			OnSelect: func() {
				if k := keyAt(); k != "" {
					reactWith(k)
				}
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				bg := core.Transparent
				hover := p.Hover
				if k := keyAt(); k != "" && messageHasOwnReaction(msgAt(), k) {
					bg = p.Selection
					hover = p.Selection
				}
				return core.Style{
					Width:          core.Pt(uiPt(quickTileSize)),
					Height:         core.Pt(uiPt(quickTileSize)),
					CornerRadius:   uiPt(6),
					Overflow:       core.Hidden,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: hover},
				}
			},
			Children: []core.Node{
				core.Show{
					When: isCustom,
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Width:          core.Pt(uiPt(quickEmojiEdge)),
								Height:         core.Pt(uiPt(quickEmojiEdge)),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								customImg.View(mediaViewSpec{
									Fit:    core.Contain,
									Style:  fillBox,
									Failed: a.mediaFailedIcon(uiPt(13)),
									Placeholder: func(*core.Scope) core.Node {
										return core.Icon{
											SVG: lucide.Image(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: uiPt(13), Color: a.roles().TextFaint}
											},
										}
									},
								}),
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc:   func() string { return formatReactionKeyText(keyAt()) },
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeTail,
							StyleFunc: func() core.Style {
								k := formatReactionKeyText(keyAt())
								return core.Style{
									MaxWidth:   core.Pt(uiPt(quickTileSize - 4)),
									FontSize:   quickReactionFontSize(k),
									FontWeight: core.FontWeightMedium,
									Color:      a.roles().Text,
								}
							},
						}
					},
				},
			},
		}
	}

	row1 := make([]core.Node, 0, 5)
	for i := range 5 {
		row1 = append(row1, emojiBtn(i))
	}
	row2 := make([]core.Node, 0, 5)
	for i := 5; i < 9; i++ {
		row2 = append(row2, emojiBtn(i))
	}
	row2 = append(row2, base.MenuItem{
		LabelFunc:       func() string { return locales.ReactionMore(cx) },
		NoCloseOnSelect: true,
		OnSelect:        openMore,
		StyleFunc: func() core.Style {
			p := a.roles()
			return core.Style{
				Width:          core.Pt(uiPt(quickTileSize)),
				Height:         core.Pt(uiPt(quickTileSize)),
				CornerRadius:   uiPt(6),
				Background:     p.Fill,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.FillStrong},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Ellipsis(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: uiPt(14),
						Color:    a.roles().Text,
					}
				},
			},
		},
	})

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   edgesXY(uiPt(6), uiPt(3)),
			Gap:       uiPt(4),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            uiPt(4),
				},
				Children: row1,
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            uiPt(4),
				},
				Children: row2,
			},
		},
	}
}

// adwMessageContextMenu renders a message right-click popover with the 2x4
// quick-reaction bar at the top and opens the full emoji & custom reaction
// picker in its own overlay when the user clicks "More reactions" ("...").
func (a *App) adwMessageContextMenu(
	cx *core.Scope,
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	msgAt func() *state.Message,
	reactWith func(key string),
	noLongPress bool,
	openAtOut *func(core.Point),
	items ...core.Node,
) core.Node {
	menuOpen := core.NewSignal(cx, false)
	showPicker := core.NewSignal(cx, false)
	selectionMenu := core.NewSignal(cx, false)
	menuAnchor := core.NewSignal(cx, core.Point{})
	pickerAnchor := core.NewSignal(cx, core.Bounds{})
	consumeOutside := core.NewSignal(cx, false)

	if openAtOut != nil {
		*openAtOut = func(pt core.Point) {
			m := msgAt()
			if m != nil && m.IsIgnored {
				return
			}
			menuAnchor.Set(pt)
			pickerAnchor.Set(core.Bounds{Origin: pt})
			selectionMenu.Set(a.hasSelectedMessages() && m != nil && a.isMessageSelected(m.EventID))
			showPicker.Set(false)
			consumeOutside.Set(true)
			menuOpen.Set(true)
			if onOpenChange != nil {
				onOpenChange(true, base.ReasonContextMenu)
			}
		}
	}

	closeMenu := func() {
		wasOpen := menuOpen.GetUntracked() || showPicker.GetUntracked()
		menuOpen.Set(false)
		showPicker.Set(false)
		consumeOutside.Set(false)
		if wasOpen && onOpenChange != nil {
			onOpenChange(false, 0)
		}
	}

	closePicker := func() {
		wasOpen := showPicker.GetUntracked()
		showPicker.Set(false)
		consumeOutside.Set(false)
		if wasOpen && !menuOpen.GetUntracked() && onOpenChange != nil {
			onOpenChange(false, 0)
		}
	}

	// Close the selection context menu if selection mode ends while it is open
	// (e.g. via Escape or the toolbar Close button), while keeping selectionMenu
	// latched so the closing transition never morphs into the normal menu.
	cx.Effect(func() {
		if !a.hasSelectedMessages() && menuOpen.GetUntracked() && selectionMenu.GetUntracked() {
			closeMenu()
		}
	})

	normalItems := make([]core.Node, 0, 1+len(items))
	normalItems = append(normalItems,
		// Built when the popup mounts, not per message row: the bar's memo,
		// media tracking, and ten tiles were most of a row's allocations.
		core.Show{
			When: func() bool {
				m := msgAt()
				if m != nil && a.isReadOnlyRoom(m.RoomID) {
					return false
				}
				return m == nil || m.SendError == ""
			},
			Then: func(barCx *core.Scope) core.Node {
				return core.Group{
					a.messageReactionMenuBar(barCx, msgAt, reactWith, func() {
						showPicker.Set(true)
						menuOpen.Set(false)
					}),
					a.adwContextMenuSeparator(),
				}
			},
		},
	)
	normalItems = append(normalItems, items...)

	return core.Group{
		base.ContextMenu{
			Open:                menuOpen.Get,
			NoLongPress:         noLongPress,
			AnchorAt:            menuAnchor.Get,
			ConsumeOutsidePress: consumeOutside.Get,
			OnPosition: func(pos core.OverlayPosition) {
				if pos.Anchor != (core.Bounds{}) {
					pickerAnchor.Set(pos.Anchor)
				}
			},
			OnOpenChange: func(open bool, r base.Reason) {
				if open {
					m := msgAt()
					if m != nil && m.IsIgnored {
						return
					}
					selectionMenu.Set(a.hasSelectedMessages() && m != nil && a.isMessageSelected(m.EventID))
					consumeOutside.Set(r == base.ReasonLongPress)
					showPicker.Set(false)
				} else if !showPicker.GetUntracked() {
					consumeOutside.Set(false)
				}
				menuOpen.Set(open)
				if onOpenChange != nil && (open || !showPicker.GetUntracked()) {
					onOpenChange(open, r)
				}
			},
			Style:         style,
			Offset:        uiPt(4),
			Margin:        uiPt(8),
			StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: uiPt(-4)}},
			EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
			PopupStyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{
					MinWidth:     core.Pt(uiPt(208)),
					MaxWidth:     core.Pt(uiPt(280)),
					Padding:      core.All(uiPt(5)),
					CornerRadius: uiPt(10),
					Background:   p.Popover,
					BorderWidth:  1,
					BorderColor:  p.Border,
					Color:        p.Text,
					TextAlign:    core.TextAlignStart,
					FontFamily:   a.effectiveUIFontFamilyOverride(),
					Gap:          uiPt(2),
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
					Transition: core.Transition{
						Duration:   140 * time.Millisecond,
						Easing:     snappyCurve,
						Properties: core.TransitionOpacity | core.TransitionTransform,
					},
				}
			},
			Trigger: trigger,
			Children: []core.Node{
				core.Show{
					When: selectionMenu.Get,
					Then: func(selCx *core.Scope) core.Node {
						return core.Group{
							a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgSelectCopyConversation(selCx) }, func() {
								closeMenu()
								a.copySelectedConversation(selCx)
							}),
							a.adwContextMenuItemFunc(lucide.Image, func() string { return locales.MsgSelectGenerateImage(selCx) }, func() {
								closeMenu()
								a.startExportSelectedMessagesImage(selCx)
							}),
							core.Show{
								When: a.canForwardSelectedMessages,
								Then: func(fwdCx *core.Scope) core.Node {
									return a.adwContextMenuItemFunc(lucide.Forward, func() string { return locales.MsgForward(fwdCx) }, func() {
										closeMenu()
										a.forwardSelectedMessages()
									})
								},
							},
							a.adwContextMenuSeparator(),
							a.adwContextMenuItemFunc(lucide.X, func() string { return locales.MsgSelectCancel(selCx) }, func() {
								closeMenu()
								a.clearMessageSelection()
							}),
							core.Show{
								When: a.canDeleteSelectedMessages,
								Then: func(delCx *core.Scope) core.Node {
									return core.Group{
										a.adwContextMenuSeparator(),
										a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(delCx) }, func() {
											closeMenu()
											a.deleteSelectedMessages(delCx)
										}),
									}
								},
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Group(normalItems)
					},
				},
			},
		},
		core.Show{
			When: showPicker.Get,
			Then: func(pickerCx *core.Scope) core.Node {
				useBackdrop := core.Untracked(pickerCx, consumeOutside.Get) || core.Untracked(pickerCx, func() bool { return touchInput(pickerCx) })
				popup := core.Overlay{
					AnchorBounds:   pickerAnchor.Get,
					Placement:      core.PlaceBottom,
					Align:          core.AlignStart,
					Offset:         uiPt(4),
					Margin:         uiPt(8),
					HoldToRoom:     true,
					Role:           core.RoleDialog,
					TestID:         "message-reaction-picker",
					OnPressOutside: func(core.Point) { closePicker() },
					OnCancel:       closePicker,
					StyleFunc: func() core.Style {
						p := a.roles()
						return core.Style{
							Padding:      core.All(0),
							CornerRadius: uiPt(10),
							Background:   p.Popover,
							BorderWidth:  1,
							BorderColor:  p.Border,
							TextAlign:    core.TextAlignStart,
							FontFamily:   a.effectiveUIFontFamilyOverride(),
							Overflow:     core.Hidden,
							Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
						}
					},
					Children: []core.Node{
						func() core.Node {
							rw, rh := core.Points(328), core.Points(380)
							if isMobilePlatform(pickerCx) {
								rw, rh = 312, 320
								if win := core.Untracked(pickerCx, pickerCx.Env().Window); win.Width > 0 && win.Height > 0 {
									if maxW := win.Width - uiPt(24); maxW > 0 && rw > maxW {
										rw = maxW
									}
									if maxH := core.Points(float64(win.Height) * 0.48); maxH > 0 && rh > maxH {
										rh = maxH
									}
								}
							}
							return a.emojiPickerPanel(pickerCx, emojiPickerOptions{
								RoomID: func() id.RoomID {
									if m := msgAt(); m != nil && m.RoomID != "" {
										return m.RoomID
									}
									return a.selectedRoom.Get()
								},
								Width:            rw,
								Height:           rh,
								AllowFreeform:    true,
								AllowCustomPacks: true,
								OnCancel:         closePicker,
								OnSelect: func(key string) {
									closePicker()
									reactWith(key)
								},
							})
						}(),
					},
				}
				if !useBackdrop {
					return popup
				}
				backdrop := core.Overlay{
					Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Width: core.Pct(100), Height: core.Pct(100)},
					Children: []core.Node{
						core.View{
							Style:   core.Style{Width: core.Pct(100), Height: core.Pct(100)},
							NoFocus: true,
							OnPress: func(core.PressEvent) { closePicker() },
						},
					},
				}
				return core.Group{backdrop, popup}
			},
		},
	}
}

func (a *App) renderMessageMenuAction(cx *core.Scope, action messageMenuAction) core.Node {
	label := func() string {
		if action.Label == nil {
			return ""
		}
		return action.Label(cx)
	}
	onSelect := func() {
		if action.OnSelect != nil {
			action.OnSelect(cx)
		}
	}
	if action.Destructive {
		return a.adwContextMenuDestructiveItemFunc(action.Icon, label, onSelect)
	}
	return a.adwContextMenuItemFunc(action.Icon, label, onSelect)
}

func (a *App) renderMessageMenuEntry(cx *core.Scope, entry messageMenuEntry) core.Node {
	switch entry.Kind {
	case messageMenuSplit:
		primary, secondary := entry.Primary, entry.Secondary
		return core.Group{
			core.Show{
				When: func() bool { return actionVisible(primary) && actionVisible(secondary) },
				Then: func(rowCx *core.Scope) core.Node {
					return a.adwContextMenuSplitRow(
						rowCx,
						primary.Icon,
						func() string { return primary.Label(rowCx) },
						primary.Destructive,
						func() {
							if primary.OnSelect != nil {
								primary.OnSelect(rowCx)
							}
						},
						secondary.Icon,
						func() string { return secondary.Label(rowCx) },
						secondary.Destructive,
						func() {
							if secondary.OnSelect != nil {
								secondary.OnSelect(rowCx)
							}
						},
					)
				},
			},
			core.Show{
				When: func() bool { return actionVisible(primary) && !actionVisible(secondary) },
				Then: func(rowCx *core.Scope) core.Node { return a.renderMessageMenuAction(rowCx, primary) },
			},
			core.Show{
				When: func() bool { return !actionVisible(primary) && actionVisible(secondary) },
				Then: func(rowCx *core.Scope) core.Node { return a.renderMessageMenuAction(rowCx, secondary) },
			},
		}
	case messageMenuSubmenu:
		items := entry.Items
		visibleCount := func() int {
			n := 0
			for _, item := range items {
				if actionVisible(item) {
					n++
				}
			}
			return n
		}
		itemNodes := func() []core.Node {
			nodes := make([]core.Node, 0, len(items))
			for _, item := range items {
				act := item
				nodes = append(nodes, core.Show{
					When: func() bool { return actionVisible(act) },
					Then: func(itemCx *core.Scope) core.Node { return a.renderMessageMenuAction(itemCx, act) },
				})
			}
			return nodes
		}
		return core.Group{
			core.Show{
				When: func() bool { return visibleCount() == 1 },
				Then: func(*core.Scope) core.Node { return core.Group(itemNodes()) },
			},
			core.Show{
				When: func() bool { return visibleCount() >= 2 },
				Then: func(subCx *core.Scope) core.Node {
					return a.adwContextMenuSubmenuFunc(
						subCx,
						entry.Key,
						entry.Icon,
						func() string { return entry.Label(subCx) },
						itemNodes()...,
					)
				},
			},
		}
	default:
		action := entry.Action
		return core.Show{
			When: func() bool { return actionVisible(action) },
			Then: func(itemCx *core.Scope) core.Node { return a.renderMessageMenuAction(itemCx, action) },
		}
	}
}

func (a *App) renderMessageMenuSections(cx *core.Scope, sections []messageMenuSection) core.Node {
	var nodes []core.Node
	for i := range sections {
		idx := i
		if idx > 0 {
			nodes = append(nodes, core.Show{
				When: func() bool {
					if !sectionVisible(sections[idx]) {
						return false
					}
					for prev := range idx {
						if sectionVisible(sections[prev]) {
							return true
						}
					}
					return false
				},
				Then: func(*core.Scope) core.Node { return a.adwContextMenuSeparator() },
			})
		}
		for _, entry := range sections[idx].Entries {
			nodes = append(nodes, a.renderMessageMenuEntry(cx, entry))
		}
	}
	return core.Group(nodes)
}

func (a *App) adwUnifiedMessageContextMenu(
	cx *core.Scope,
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	target messageMenuTarget,
) core.Node {
	reactWith := func(key string) { a.toggleMessageReaction(target.Message(), key) }
	return a.adwMessageContextMenu(
		cx,
		style,
		onOpenChange,
		trigger,
		target.Message,
		reactWith,
		target.NoLongPress,
		target.OpenAt,
		core.Func(func(menuCx *core.Scope) core.Node {
			return a.renderMessageMenuSections(menuCx, a.buildMessageMenuSections(target))
		}),
	)
}

func (a *App) adwAttachmentPaneContextMenu(
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	target messageMenuTarget,
) core.Node {
	return a.adwContextMenu(
		style,
		onOpenChange,
		trigger,
		core.Func(func(menuCx *core.Scope) core.Node {
			return a.renderMessageMenuSections(menuCx, a.buildMessageMenuSections(target))
		}),
	)
}

type saveEmojiTarget struct {
	MXC                id.ContentURIString
	LocalPath          string
	LocalCleanup       func()
	Filename           string
	SuggestedShortcode string
	IsSticker          bool
	SelectableUsage    bool
	Body               string
	Animated           *bool
	MIME               string
	Width              int
	Height             int
	Size               int64
}

func (a *App) getReactionDetails(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails {
	if a.reactionDetailsFn != nil {
		return a.reactionDetailsFn(roomID, eventID, key)
	}
	if a.matrix != nil {
		return a.matrix.GetReactionDetails(context.Background(), roomID, eventID, key)
	}
	return matrix.ReactionDetails{Key: key}
}

// adwReactionPillContextMenu wraps a single reaction pill with a right-click
// anchored menu showing a bounded scrollable list of users who reacted
// (clickable to open User Details) plus reaction and MSC2545/MSC4459 pack
// actions. Anchoring to the pill keeps the menu moving with timeline scrolls
// and closes it once the pill scrolls out of sight.
func (a *App) adwReactionPillContextMenu(
	cx *core.Scope,
	trigger core.Node,
	msgAt func() *state.Message,
	reactionAt func() state.Reaction,
) core.Node {
	const (
		reactionMenuHold        = 400 * time.Millisecond
		reactionMenuSlopSquared = 10 * 10
	)
	anchor := new(core.Ref)
	open := core.NewSignal(cx, false)
	detailsSig := core.NewSignal[*matrix.ReactionDetails](cx, nil)
	getDetails := func() matrix.ReactionDetails {
		if d := detailsSig.Get(); d != nil {
			return *d
		}
		return matrix.ReactionDetails{}
	}

	refreshDetails := func() {
		m := msgAt()
		r := reactionAt()
		if m == nil || r.Key == "" {
			detailsSig.Set(nil)
			return
		}
		d := a.getReactionDetails(m.RoomID, m.EventID, r.Key)
		detailsSig.Set(&d)
	}

	openMenu := func() {
		refreshDetails()
		open.Set(true)
	}

	var stopHold func() bool
	var holdAt core.Point
	endHold := func() {
		if stopHold != nil {
			stopHold()
			stopHold = nil
		}
	}

	items := []core.Node{
		// Bounded scrollable "Reacted by" list
		core.Show{
			When: func() bool { return len(getDetails().Senders) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Text{
						ContentFunc: func() string {
							n := len(getDetails().Senders)
							return locales.ReactionReactedBy(cx, strconv.Itoa(n))
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   uiPt(11.5),
								FontWeight: core.FontWeightSemibold,
								Color:      a.roles().TextMuted,
								Padding:    edgesXY(uiPt(10), uiPt(4)),
							}
						},
					},
					core.Scroll{
						Style: core.Style{
							MaxHeight: core.Pt(uiPt(180)),
							MinWidth:  core.Pt(uiPt(200)),
							MaxWidth:  core.Pt(uiPt(240)),
						},
						Children: []core.Node{
							core.Each(
								func() []matrix.ReactionSender { return getDetails().Senders },
								func(s matrix.ReactionSender) id.UserID { return s.UserID },
								func(cx *core.Scope, itemFn func() matrix.ReactionSender, _ func() int) core.Node {
									return core.View{
										Role:      core.RoleMenuItem,
										LabelFunc: func() string { return itemFn().DisplayName },
										OnPress: func(core.PressEvent) {
											open.Set(false)
											s := itemFn()
											if s.UserID == "" {
												return
											}
											rid := a.selectedRoom.Get()
											if m := msgAt(); m != nil && m.RoomID != "" {
												rid = m.RoomID
											}
											a.openUserDetails(cx, s.UserID, rid)
										},
										StyleFunc: func() core.Style {
											p := a.roles()
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												MinHeight:    core.Pt(uiPt(30)),
												Padding:      edgesXY(uiPt(8), uiPt(3)),
												Gap:          uiPt(8),
												CornerRadius: uiPt(7),
												Cursor:       core.CursorPointer,
												Hover:        &core.Style{Background: p.Hover},
												Active:       &core.Style{Background: p.Active},
											}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{FlexShrink: core.NoShrink},
												Children: []core.Node{
													a.adwAvatar(
														cx,
														func() id.ContentURIString { return itemFn().AvatarMXC },
														func() string { return itemFn().Abbr },
														func() int { return itemFn().ColorIndex },
														uiPt(20),
														uiPt(999),
														uiPt(9),
													),
												},
											},
											core.Text{
												ContentFunc: func() string { return itemFn().DisplayName },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														FlexShrink: core.Shrink(1),
														MinWidth:   core.Pt(0),
														FontSize:   uiPt(13),
														Color:      a.roles().Text,
													}
												},
											},
										},
									}
								},
							),
						},
					},
					a.adwContextMenuSeparator(),
				}
			},
		},
		// Toggle own reaction
		a.adwAnchoredMenuItemFunc(
			open,
			lucide.FaceSlightlySmiling,
			func() string {
				if reactionAt().Reacted {
					return locales.ReactionRemove(cx)
				}
				return locales.ReactionAdd(cx)
			},
			func() {
				a.toggleMessageReaction(msgAt(), reactionAt().Key)
			},
		),
		// Custom mxc:// reaction pack actions
		core.Show{
			When: func() bool {
				r := reactionAt()
				return isMXCReactionKey(r.Key) && !getDetails().InPersonal
			},
			Then: func(*core.Scope) core.Node {
				return a.adwAnchoredMenuItemFunc(open, lucide.Plus, func() string { return locales.ReactionSavePersonalPack(cx) }, func() {
					r := reactionAt()
					if !isMXCReactionKey(r.Key) {
						return
					}
					suggested := ""
					if d := getDetails(); d.SourcePack != nil && d.SourcePack.Shortcode != "" {
						suggested = d.SourcePack.Shortcode
					}
					a.saveEmojiTarget.Set(&saveEmojiTarget{
						MXC:                id.ContentURIString(r.Key),
						SuggestedShortcode: suggested,
					})
				})
			},
		},
		core.Show{
			When: func() bool {
				r := reactionAt()
				d := getDetails()
				return isMXCReactionKey(r.Key) && d.SourcePack != nil && d.SourcePack.RoomID != "" && !d.Subscribed
			},
			Then: func(*core.Scope) core.Node {
				return a.adwAnchoredMenuItemFunc(open, lucide.Layers, func() string { return locales.ReactionAddPack(cx) }, func() {
					d := getDetails()
					if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
						return
					}
					ref := *d.SourcePack
					a.showToast(locales.ReactionAddingPack(cx))
					svc := a.matrix
					go func() {
						err := svc.SubscribeToRoomPack(context.Background(), ref)
						cx.Post(func() {
							if err != nil {
								a.showErrorToast(err, locales.ReactionAddPackFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							a.showToast(locales.ReactionAddedPack(cx))
						})
					}()
				})
			},
		},
		core.Show{
			When: func() bool {
				r := reactionAt()
				d := getDetails()
				return isMXCReactionKey(r.Key) && d.SourcePack != nil && d.SourcePack.RoomID != ""
			},
			Then: func(*core.Scope) core.Node {
				return a.adwAnchoredMenuItemFunc(open, lucide.ArrowUpRight, func() string { return locales.ReactionOpenPackRoom(cx) }, func() {
					d := getDetails()
					if d.SourcePack == nil || d.SourcePack.RoomID == "" {
						return
					}
					rid := d.SourcePack.RoomID
					var joined bool
					if a.store != nil {
						a.store.WithRLock(func(st *state.Store) {
							_, joined = st.Rooms[rid]
						})
					}
					if joined {
						a.openRoom(rid)
					} else {
						a.openUnjoinedTarget(cx, string(rid), d.SourcePack.Via)
					}
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwAnchoredMenuItemFunc(
			open,
			lucide.Copy,
			func() string {
				if isMXCReactionKey(reactionAt().Key) {
					return locales.ReactionCopyImageURL(cx)
				}
				return locales.ReactionCopyEmoji(cx)
			},
			func() {
				if k := reactionAt().Key; k != "" {
					cx.SetClipboard(k)
					if isMXCReactionKey(k) {
						a.showToast(locales.ReactionCopiedImageURL(cx))
					} else {
						a.showToast(locales.ReactionCopied(cx))
					}
				}
			},
		),
	}

	return core.Group{
		core.View{
			Ref: anchor,
			Style: core.Style{
				MinWidth:   core.Pt(0),
				MaxWidth:   core.Pct(100),
				FlexShrink: core.Shrink(1),
			},
			OnContextMenu: func(core.ContextMenuEvent) { openMenu() },
			OnTouch: func(e core.TouchEvent) {
				if len(e.Touches) == 0 {
					a.reactionPillTouchActive = false
					endHold()
					return
				}
				isTouch := e.Touches[0].Pointer == core.PointerTouch || core.Untracked(cx, func() bool { return touchInput(cx) })
				if !isTouch {
					a.reactionPillTouchActive = false
					endHold()
					return
				}
				at := e.Touches[0].PagePosition
				switch e.Phase {
				case core.TouchStart:
					endHold()
					a.reactionPillTouchActive = true
					if len(e.Touches) != 1 {
						return
					}
					holdAt = at
					stopHold = cx.AfterFunc(reactionMenuHold, func() {
						stopHold = nil
						cx.ClearTextSelection()
						anchor.CancelPress()
						openMenu()
					})
				case core.TouchMove:
					if dx, dy := at.X-holdAt.X, at.Y-holdAt.Y; dx*dx+dy*dy > uiPt(reactionMenuSlopSquared) {
						endHold()
					}
				default:
					a.reactionPillTouchActive = false
					endHold()
				}
			},
			Children: []core.Node{trigger},
		},
		core.Show{
			When: open.Get,
			Then: func(popCx *core.Scope) core.Node {
				popup := core.Overlay{
					Anchor:        anchor,
					AnchorContent: true,
					Placement:     core.PlaceTop,
					Align:         core.AlignStart,
					Offset:        uiPt(4),
					Margin:        uiPt(8),
					HoldToRoom:    true,
					Role:          core.RoleMenu,
					OnPosition: func(p core.OverlayPosition) {
						if p.AnchorHidden {
							open.Set(false)
						}
					},
					OnPressOutside: func(core.Point) { open.Set(false) },
					OnCancel:       func() { open.Set(false) },
					StyleFunc:      a.adwMenuPopupStyle,
					Children:       items,
				}
				if !core.Untracked(popCx, func() bool { return touchInput(popCx) }) {
					return popup
				}
				backdrop := core.Overlay{
					Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
					Children: []core.Node{
						core.View{
							Style:   core.Style{Width: core.Pct(100), Height: core.Pct(100)},
							NoFocus: true,
							OnPress: func(core.PressEvent) { open.Set(false) },
						},
					},
				}
				return core.Group{backdrop, popup}
			},
		},
	}
}
