// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/theme"
)

func (a *App) messageRowContextMenu(
	cx *core.Scope, row *messageRowContent, trigger core.Node,
	selectedText *core.LinkedSignal[string], contextMenuOpen *core.Signal[bool], openMenuAt *func(core.Point),
) core.Node {
	msgAt := row.message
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

	// Moving into the menu leaves the link. Clicking an item clears the
	// text selection before OnSelect, so snapshot both when the menu opens.
	menuLink := core.NewSignal(cx, "")
	menuSelection := core.NewSignal(cx, "")

	return a.adwUnifiedMessageContextMenu(
		cx,
		core.Style{Width: core.Pct(100)},
		func(open bool, _ base.Reason) {
			contextMenuOpen.Set(open)
			if open {
				menuSelection.Set(selectedText.Get())
				menuLink.Set(row.hoveredLink.Get())
				refreshStickerDetails()
			}
		},
		trigger,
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
			OpenAt:            openMenuAt,
		},
	)
}

func (a *App) bindMessageReplySwipe(cx *core.Scope, row *messageRowContent) *horizontalSwipe {
	msgAt := row.message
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
	row.swipeStyle = &core.AnimatedStyle{TranslateX: swipe.TranslateX}
	row.fade = func() core.Node {
		return core.Show{
			When: swipe.Revealed.Get,
			Then: func(*core.Scope) core.Node {
				fade := core.Interpolate(swipe.TranslateX, core.Interpolation{
					Input: []float64{-float64(uiPt(swipe.cfg.Threshold)) / 3, 0}, Output: []float64{1, 0},
				})
				return core.View{
					StyleFunc: func() core.Style {
						p := a.roles()
						bg := p.View
						if m := msgAt(); m != nil && m.EventID != "" && a.highlightedEvent != nil && a.highlightedEvent.Get() == m.EventID {
							bg = p.Active.Over(bg)
						}
						if row.hovered() {
							bg = p.Hover.Over(bg)
						}
						return core.Style{
							Position:      core.Absolute,
							Top:           core.Pt(0),
							Bottom:        core.Pt(0),
							Left:          core.Pt(0),
							Width:         core.Pt(uiPt(28)),
							PointerEvents: core.PointerEventsNone,
							Animated:      &core.AnimatedStyle{Opacity: fade},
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
	return swipe
}

func (a *App) messageSwipeIndicator(row *messageRowContent, swipe *horizontalSwipe) core.Node {
	return core.Show{
		When: swipe.Revealed.Get,
		Then: func(*core.Scope) core.Node {
			pull := []float64{-float64(uiPt(swipe.cfg.Threshold)), 0}
			opacity := core.Interpolate(swipe.TranslateX, core.Interpolation{Input: pull, Output: []float64{1, 0}})
			scale := core.Interpolate(swipe.TranslateX, core.Interpolation{Input: pull, Output: []float64{1, 0.7}})
			indicator := &core.AnimatedStyle{Opacity: opacity, ScaleX: scale, ScaleY: scale}
			return core.View{
				TestID: "message-swipe-reply-indicator",
				StyleFunc: func() core.Style {
					box := row.box()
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
							bg := p.Fill
							if swipe.Armed.Get() {
								bg = p.Accent
							}
							return core.Style{
								Width:          core.Pt(uiPt(28)),
								Height:         core.Pt(uiPt(28)),
								CornerRadius:   uiPt(999),
								Background:     bg,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Animated:       indicator,
								Transition:     motionTransitionBg(),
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
	}
}

func (a *App) messageSelectionIndicator(row *messageRowContent) core.Node {
	return core.Show{
		When: row.selected,
		Then: func(*core.Scope) core.Node {
			return core.View{
				TestID:        "message-selection-indicator",
				PointerEvents: core.PointerEventsNone,
				StyleFunc: func() core.Style {
					box := row.box()
					fade := a.selectionFade()
					left := uiPt(core.Points(4))
					if box.padL < uiPt(16) {
						left = uiPt(3)
					}
					return core.Style{
						Position:     core.Absolute,
						Top:          core.Pt(uiPt(4)),
						Bottom:       core.Pt(uiPt(4)),
						Left:         core.Pt(left),
						Opacity:      fade.Opacity,
						Transition:   fade.Transition,
						Width:        core.Pt(uiPt(4)),
						CornerRadius: uiPt(999),
						Background:   a.roles().Accent,
					}
				},
			}
		},
	}
}

func (a *App) messageRowSelectionBar(cx *core.Scope, row *messageRowContent, selectedText *core.LinkedSignal[string], selectionBounds *core.LinkedSignal[core.Bounds]) core.Node {
	return core.Show{
		When: func() bool {
			return !isMobilePlatform(cx) && a.hasSelectedMessages() && row.selected() && selectedText.Get() != "" && selectionBounds.Get().Size.Height > 0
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
	}
}

func (a *App) messageSelectionOverlay(row *messageRowContent, rowMouseEnter func(core.MouseEvent)) core.Node {
	msgAt := row.message
	return core.Show{
		When: func() bool { return a.hasSelectedMessages() && !row.selected() },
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
	}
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

func (a *App) messageCompactTimestamp(row *messageRowContent) core.Node {
	if row.displayOnly || !row.pool.compact {
		return nil
	}
	msgAt := row.message
	return core.Show{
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

func (a *App) messageForwardLabel(cx *core.Scope, row *messageRowContent) core.Node {
	if !row.displayOnly {
		return a.forwardAttribution(row.message)
	}
	m := row.message()
	if m == nil || m.Forward == nil {
		return nil
	}
	label := locales.MsgForwardedMessage(cx)
	if m.Forward.Sender != "" {
		name := m.Forward.SenderName
		if name == "" {
			name = string(m.Forward.Sender)
		}
		label = locales.MsgForwardedFrom(cx, name)
	}
	return core.Text{Content: label, Style: core.Style{FontSize: a.chatTextPt(uiPt(12.5)), Color: theme.ColorTextMuted}}
}

type replySnippetPlacement uint8

const (
	snippetMessage replySnippetPlacement = iota
	snippetComposer
	snippetPinned
)

func (a *App) replySnippet(doc func() (textview.Document, []state.PreviewThumb), placement replySnippetPlacement) core.Node {
	return a.richPreviewTextView(doc, 1, func() core.Style {
		style := core.Style{FontSize: uiPt(12.5), Color: theme.ColorTextMuted}
		if placement != snippetPinned {
			style.FlexGrow = 1
			style.MinWidth = core.Pt(0)
		}
		if placement == snippetMessage {
			style.FontSize = a.chatTextPt(style.FontSize)
		}
		return style
	}, uiPt(16))
}

func (a *App) messageReply(row *messageRowContent) core.Node {
	msgAt := row.message
	return core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.ReplyTo != nil
		},
		Then: func(cx *core.Scope) core.Node {
			if row.displayOnly {
				ref := msgAt().ReplyTo
				var sender core.Node
				if ref.Sender != "" && (!ref.IsIgnored || a.chatIgnoredMessagesMode().ShowsSender()) {
					sender = core.Text{
						Content:  formatReplySenderName(locales.For(cx), ref),
						MaxLines: 1,
						Style:    core.Style{FontSize: a.chatTextPt(uiPt(12.5)), Color: theme.ColorText},
					}
				}
				return core.View{
					Style: core.Style{Direction: core.Row, Gap: uiPt(7), Margin: core.Edges{Left: uiPt(18), Bottom: uiPt(4)}},
					Children: []core.Node{
						core.Icon{SVG: lucide.Reply(), Style: core.Style{FontSize: uiPt(12), Color: theme.ColorTextMuted}},
						sender,
						a.messageReplySnippet(cx, msgAt),
					},
				}
			}
			replyMenuOpen := core.NewSignal(cx, false)
			return core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:     core.Row,
						AlignItems:    core.AlignCenter,
						Gap:           uiPt(7),
						Margin:        core.Edges{Left: uiPt(18), Bottom: uiPt(4)},
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: []core.Node{
					// Curved reply spine stays anchored above the stationary avatar gutter.
					core.View{
						Style: core.Style{
							Width:       core.Pt(uiPt(22)),
							Height:      core.Pt(uiPt(10)),
							Borders:     core.Edges{Left: uiPt(2), Top: uiPt(2)},
							BorderColor: theme.ColorFillStrong,
							CornerRadii: core.Corners{TopLeft: uiPt(7)},
							Margin:      core.Edges{Top: uiPt(5)},
							FlexShrink:  core.NoShrink,
						},
					},
					core.View{
						Style: core.Style{
							FlexGrow: 1,
							MinWidth: core.Pt(0),
							Position: core.Relative,
							Overflow: core.Hidden,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(7),
									Animated:   row.swipeStyle,
								},
								Children: []core.Node{
									// Individual interactive pill for the replied-to user
									core.Show{
										When: func() bool {
											m := msgAt()
											if m == nil || m.ReplyTo == nil || m.ReplyTo.Sender == "" {
												return false
											}
											return !m.ReplyTo.IsIgnored || a.chatIgnoredMessagesMode().ShowsSender()
										},
										Then: func(cx *core.Scope) core.Node {
											return a.adwUserPill(cx, adwUserPillOptions{
												TextScale: a.chatTextScaleFactor,
												UserID: func() id.UserID {
													if m := msgAt(); m != nil && m.ReplyTo != nil {
														return m.ReplyTo.Sender
													}
													return ""
												},
												RoomID: func() id.RoomID {
													if m := msgAt(); m != nil {
														return m.RoomID
													}
													return a.selectedRoom.Get()
												},
												FallbackName: func() string {
													if m := msgAt(); m != nil && m.ReplyTo != nil {
														return formatReplySenderName(locales.For(cx), m.ReplyTo)
													}
													return ""
												},
												FallbackAbbr: func() string {
													if m := msgAt(); m != nil && m.ReplyTo != nil {
														return m.ReplyTo.SenderAbbr
													}
													return ""
												},
												FallbackMXC: func() id.ContentURIString {
													if m := msgAt(); m != nil && m.ReplyTo != nil {
														return m.ReplyTo.SenderAvatarMXC
													}
													return ""
												},
												FallbackColor: func() int {
													if m := msgAt(); m != nil && m.ReplyTo != nil {
														return m.ReplyTo.ColorIndex
													}
													return 0
												},
												LabelFormat: func(name string) string { return locales.MsgRepliedUserLabel(cx, name) },
												Opacity:     replyUserPillOpacity,
											})
										},
									},
									// Clickable replied-to snippet (left-click jumps to original message;
									// right-click opens the replied-to message's context menu)
									a.adwReplySnippetContextMenu(
										cx,
										core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
										func(open bool, _ base.Reason) {
											replyMenuOpen.Set(open)
										},
										core.View{
											LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
											Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
											OnMouseDown: func(e core.MouseButtonEvent) {
												if a.backMouseButton(cx, e) {
													return
												}
												if e.Button == core.MouseButtonMiddle {
													a.noteInput()
													if m := msgAt(); m != nil && m.ReplyTo != nil && !a.hasSelectedMessagesUntracked() && a.canComposeIn(m.RoomID) {
														if target, _ := a.resolveReplyTargetMessage(m.RoomID, m.ReplyTo); target != nil && target.EventID != "" {
															cs := a.composerForMessage(target)
															if row.inThread {
																cs = a.threadComposer
															}
															a.startReplyToMessage(cs, target)
														}
													}
													return
												}
												if m := msgAt(); m != nil && m.EventID != "" {
													a.handleMessageRowMouseDown(m.RoomID, m.EventID, e)
												}
											},
											OnPress: func(core.PressEvent) {
												if m := msgAt(); m != nil && m.ReplyTo != nil && m.ReplyTo.EventID != "" {
													if m.ReplyTo.IsIgnored && !a.chatIgnoredMessagesMode().ShowsPlaceholder() {
														a.showToast(locales.MsgIgnored(cx))
														return
													}
													var from id.EventID
													if !row.inThread {
														from = m.EventID
													}
													a.jumpToMessageFromWithSource(m.RoomID, m.ReplyTo.EventID, from, jumpSourceReply)
												}
											},
											StyleFunc: func() core.Style {
												p := a.roles()
												bg := core.Transparent
												hoverBG := p.Hover
												if replyMenuOpen.Get() {
													bg = p.Active
													hoverBG = p.Active
												}
												return core.Style{
													Width:        core.Pct(100),
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Padding:      edgesXY(uiPt(6), uiPt(2)),
													CornerRadius: uiPt(6),
													Background:   bg,
													Cursor:       core.CursorPointer,
													Hover:        &core.Style{Background: hoverBG},
													Transition: core.Transition{
														Duration:   motionPane,
														Easing:     snappyCurve,
														Properties: core.TransitionBackground,
													},
												}
											},
											Children: []core.Node{
												a.messageReplySnippet(cx, msgAt),
											},
										},
										func() (*state.Message, bool) {
											if m := msgAt(); m != nil && m.ReplyTo != nil {
												return a.resolveReplyTargetMessage(m.RoomID, m.ReplyTo)
											}
											return nil, false
										},
										func() id.EventID {
											if row.inThread {
												return ""
											}
											if m := msgAt(); m != nil {
												return m.EventID
											}
											return ""
										},
									),
								},
							},
							row.fade(),
						},
					},
				},
			}
		},
	}
}

func (a *App) messageReplySnippet(cx *core.Scope, msgAt func() *state.Message) core.Node {
	return a.replySnippet(
		func() (textview.Document, []state.PreviewThumb) {
			m := msgAt()
			if m == nil || m.ReplyTo == nil {
				return textview.Document{}, nil
			}
			p := a.roles()
			return a.replyPreviewDoc(locales.For(cx), m.RoomID, m.ReplyTo, p.View, p.TextMuted)
		},
		snippetMessage,
	)
}

type messageMeta struct {
	sending, updating, edited bool
	sharedKey, trust          bool
	translated, showing       bool
	inBody, trailing          bool
}

func (a *App) projectMessageMeta(cx *core.Scope, row *messageRowContent) func() messageMeta {
	return core.NewMemo(cx, func() messageMeta {
		m := row.message()
		if m == nil {
			return messageMeta{}
		}
		meta := messageMeta{
			sending:   m.IsPending && m.SendError == "" && !m.IsRedacted,
			edited:    m.IsEdited && !m.IsRedacted,
			sharedKey: m.KeySharedBy != "" && !m.IsRedacted,
			trust:     m.SenderTrustWarning != state.NoTrustWarning && !m.IsRedacted,
			inBody:    row.pool.compact || emoteReplacesHeader(m),
		}
		if !row.displayOnly {
			meta.updating = a.messageOpRunning(pinOp(m.EventID)) || a.messageOpRunning(editOp(m.EventID))
			if cur, ok := row.replacement(); ok {
				meta.showing = !cur.Hidden
				meta.translated = meta.showing || a.isRoomTranslationActive(m.RoomID)
			}
		}
		meta.trailing = len(m.Receipts) > 0 ||
			row.pool.compact && (meta.sending || meta.updating || meta.edited) ||
			meta.inBody && (meta.sharedKey || meta.trust || meta.translated)
		return meta
	}).Get
}

func (a *App) messageBadges(cx *core.Scope, row *messageRowContent, inBody bool) core.Node {
	msgAt, meta := row.message, row.meta
	translatedBadge := func(*core.Scope) core.Node {
		return core.View{
			Role: core.RoleButton,
			LabelFunc: func() string {
				if meta().showing {
					return locales.TranslationShowOriginal(cx)
				}
				return locales.TranslationShowTranslation(cx)
			},
			Tooltip: a.tooltipFunc(func() string {
				if meta().showing {
					return locales.TranslationShowOriginal(cx)
				}
				return locales.TranslationShowTranslation(cx)
			}),
			OnPress: func(core.PressEvent) {
				if meta().showing {
					a.hideMessageTranslation(msgAt())
				} else {
					a.showMessageTranslation(msgAt())
				}
			},
			Style: core.Style{
				AlignSelf:  core.AlignCenter,
				FlexShrink: core.NoShrink,
				Cursor:     core.CursorPointer,
				Hover:      &core.Style{Opacity: core.Alpha(0.82)},
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.Languages(),
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextFaint
						if meta().showing {
							c = p.TextSecondary
						}
						return core.Style{FontSize: a.chatTextPt(uiPt(12)), Color: c}
					},
				},
			},
		}
	}
	updatingBadge := func(*core.Scope) core.Node {
		return nsui.Spinner{Size: uiPt(11), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().TextSubtle }}
	}

	sendingBadge := func(showLabel bool) core.Node {
		children := []core.Node{
			nsui.Spinner{
				Size:      uiPt(11),
				LineWidth: uiPt(1.5),
				Tint:      func() core.Color { return a.roles().TextSubtle },
			},
		}
		if showLabel {
			children = append(children, core.Text{
				ContentFunc: func() string { return locales.MsgSending(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						// The label's baseline, not the spinner's bottom, lines the badge up with the header timestamp.
						AlignSelf:  core.AlignBaseline,
						FontSize:   a.chatTextPt(uiPt(11.5)),
						Color:      a.roles().TextSubtle,
						FlexShrink: core.NoShrink,
					}
				},
			})
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgSending(cx) },
			Tooltip:   a.tooltipFunc(func() string { return locales.MsgSendingEllipsis(cx) }),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(4),
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}
	editedTooltip := func() string {
		if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
			return locales.MsgEditedAt(cx, locales.TimeShort(cx, m.EditedAt.Local()))
		}
		return locales.MsgEdited(cx)
	}

	editedBadge := func() core.Node {
		children := []core.Node{
			core.Icon{
				SVG: lucide.Pencil(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   a.chatTextPt(uiPt(11)),
						Color:      a.roles().TextSubtle,
						FlexShrink: core.NoShrink,
					}
				},
			},
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && !m.EditedAt.IsZero()
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
								return locales.TimeShort(cx, m.EditedAt.Local())
							}
							return ""
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								// The time's baseline, not the icon's bottom, lines the badge up with the header timestamp.
								AlignSelf:  core.AlignBaseline,
								FontSize:   a.chatTextPt(uiPt(11.5)),
								Color:      a.roles().TextSubtle,
								FlexShrink: core.NoShrink,
							}
						},
					}
				},
			},
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgEdited(cx) },
			Tooltip:   a.tooltipFunc(editedTooltip),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        uiPt(3),
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}

	trustBadge := func(svg *core.SVG, label func() string, user func(*state.Message) id.UserID) core.Node {
		return core.View{
			LabelFunc: label,
			Tooltip:   a.tooltipFunc(label),
			Role:      core.RoleButton,
			OnPress: func(core.PressEvent) {
				if m := msgAt(); m != nil && user(m) != "" {
					a.openUserDetails(cx, user(m), m.RoomID)
				}
			},
			Style: core.Style{
				AlignSelf:  core.AlignCenter,
				FlexShrink: core.NoShrink,
				Hover:      &core.Style{Opacity: core.Alpha(0.82)},
			},
			Children: []core.Node{
				core.Icon{
					SVG: svg,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: a.chatTextPt(uiPt(12)), Color: a.roles().TextSubtle}
					},
				},
			},
		}
	}
	senderTrustBadge := func() core.Node {
		sender := func(m *state.Message) id.UserID { return m.Sender }
		return core.Show{
			When: func() bool {
				m := msgAt()
				return m != nil && m.SenderTrustWarning == state.UnconfirmedAuthenticity
			},
			Then: func(cx *core.Scope) core.Node {
				return trustBadge(lucide.Lock(), func() string { return locales.MsgUnconfirmedAuthenticity(cx) }, sender)
			},
			Else: func(cx *core.Scope) core.Node {
				return trustBadge(lucide.ShieldAlert(), func() string { return locales.MsgSenderDeviceInsecure(cx) }, sender)
			},
		}
	}
	sharedKeyBadge := func(cx *core.Scope) core.Node {
		return trustBadge(lucide.Lock(), func() string {
			if m := msgAt(); m != nil {
				displayName := readMembers(a, func(st *state.Store) string {
					for _, member := range st.Members[m.RoomID] {
						if member.UserID == m.KeySharedBy && member.DisplayName != "" {
							return member.DisplayName
						}
					}
					return ""
				})
				name := string(m.KeySharedBy)
				if displayName != "" {
					name = locales.UserNameWithID(cx, state.NameBesideUserID(displayName, m.KeySharedBy), name)
				}
				return locales.MsgKeysSharedBy(cx, name)
			}
			return ""
		}, func(m *state.Message) id.UserID { return m.KeySharedBy })
	}
	trust := core.Group{
		core.Show{When: func() bool { return meta().inBody == inBody && meta().sharedKey }, Then: sharedKeyBadge},
		core.Show{When: func() bool { return meta().inBody == inBody && meta().trust }, Then: func(*core.Scope) core.Node { return senderTrustBadge() }},
	}
	stateBadges := core.Group{
		core.Show{When: func() bool { return meta().sending }, Then: func(*core.Scope) core.Node { return sendingBadge(!inBody) }},
		core.Show{When: func() bool { return meta().updating }, Then: updatingBadge},
		core.Show{When: func() bool { return meta().edited }, Then: func(*core.Scope) core.Node { return editedBadge() }},
	}
	translationBadge := core.Show{When: func() bool { return meta().inBody == inBody && meta().translated }, Then: translatedBadge}
	if !inBody {
		return core.Group{trust, stateBadges, translationBadge}
	}
	if !row.pool.compact {
		return core.Group{trust, translationBadge}
	}
	return core.Group{stateBadges, trust, translationBadge}
}

func (a *App) messageFailureBar(msgAt func() *state.Message) core.Node {
	retrySendAction := func() { a.retryFailedMessage(msgAt()) }
	cancelSendAction := func() { a.cancelSending(msgAt()) }
	rerequestKeyAction := func() { a.rerequestMessageKey(msgAt()) }
	actionChip := func(testID string, icon func() *core.SVG, label func() string, destructive bool, busy func() bool, onPress func()) core.Node {
		glyph := core.Icon{
			SVG: icon(),
			StyleFunc: func() core.Style {
				p := a.roles()
				c := p.Text
				if destructive {
					c = p.Danger
				}
				return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), Color: c, FlexShrink: core.NoShrink}
			},
		}
		var lead core.Node = glyph
		if busy != nil {
			lead = core.Show{
				When: busy,
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(11.5), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().Text }}
				},
				Else: func(*core.Scope) core.Node { return glyph },
			}
		}
		return core.View{
			TestID:    testID,
			LabelFunc: label,
			Role:      core.RoleButton,
			OnPress:   func(core.PressEvent) { onPress() },
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          uiPt(4),
				Padding:      edgesXY(uiPt(8), uiPt(3)),
				CornerRadius: uiPt(6),
				Background:   theme.ColorFill,
				Cursor:       core.CursorPointer,
				Hover:        &core.Style{Background: theme.ColorFillStrong},
			},
			Children: []core.Node{
				lead,
				core.Text{
					ContentFunc: label,
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.Text
						if destructive {
							c = p.Danger
						}
						return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), FontWeight: core.FontWeightMedium, Color: c}
					},
				},
			},
		}
	}
	return core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && !m.IsRedacted && (m.SendError != "" || m.DecryptionError != "" && (canRerequestKey(m) || !a.isGuestAccount()))
		},
		Then: func(cx *core.Scope) core.Node {
			unverifiedDevice := func() bool {
				return readAccount(a, func(st *state.Store) bool {
					return accountEncryptionTrust(st.Account) != accountTrustOK
				})
			}
			failedSend := func() bool {
				m := msgAt()
				return m != nil && m.SendError != ""
			}
			return core.View{
				StyleFunc: func() core.Style {
					style := core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Margin: core.Edges{Top: uiPt(4)}, Gap: uiPt(8)}
					if !failedSend() {
						style.Wrap = core.Wrap
						style.Gap = uiPt(6)
					}
					return style
				},
				Children: []core.Node{core.Show{
					When: failedSend,
					Then: func(errCx *core.Scope) core.Node {
						return core.Group{
							core.View{
								Tooltip: a.tooltipFunc(func() string {
									if m := msgAt(); m != nil && m.SendAborted {
										return locales.MsgSendAbortedHint(errCx)
									} else if m != nil && m.SendError != "" {
										return m.SendError
									}
									return locales.MsgFailedToSend(errCx)
								}),
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(5),
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.CircleAlert(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: a.chatTextPt(uiPt(13)), Color: a.roles().Danger, FlexShrink: core.NoShrink}
										},
									},
									core.Text{
										ContentFunc: func() string {
											if m := msgAt(); m != nil && m.SendAborted {
												return locales.MsgSendAborted(errCx)
											}
											return locales.MsgFailedToSend(errCx)
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   a.chatTextPt(uiPt(12)),
												FontWeight: core.FontWeightMedium,
												Color:      a.roles().Danger,
											}
										},
									},
								},
							},
							actionChip("", lucide.RotateCw, func() string { return locales.MsgRetry(errCx) }, false, func() bool {
								m := msgAt()
								return m != nil && a.messageOpRunning(resendOp(m.EventID))
							}, retrySendAction),
							actionChip("", lucide.X, func() string { return locales.CommonCancel(errCx) }, true, nil, cancelSendAction),
						}
					},
					Else: func(decCx *core.Scope) core.Node {
						return core.Group{
							core.Show{
								When: func() bool { return canRerequestKey(msgAt()) },
								Then: func(decCx *core.Scope) core.Node {
									return actionChip("message-rerequest-key", lucide.RotateCw, func() string { return locales.MsgRerequestKey(decCx) }, false, func() bool {
										m := msgAt()
										return m != nil && a.messageOpRunning(rerequestKeyOp(m.EventID))
									}, rerequestKeyAction)
								},
							},
							core.Show{
								When: func() bool { return !a.isGuestAccount() },
								Then: func(decCx *core.Scope) core.Node {
									return core.Show{
										When: unverifiedDevice,
										Then: func(decCx *core.Scope) core.Node {
											return actionChip("message-decrypt-verify", lucide.Shield, func() string { return locales.VerifyThisDeviceTitle(decCx) }, false, nil, func() {
												a.settingsReveal.Set(locales.SettingsSecurityMatrixEncryption(decCx))
												a.openSettingsTab("privacy")
											})
										},
										Else: func(decCx *core.Scope) core.Node {
											return actionChip("message-decrypt-recovery", lucide.KeyRound, func() string { return locales.MsgDecryptKeyRecovery(decCx) }, false, nil, func() {
												a.settingsReveal.Set(locales.SettingsSecurityGroupRecovery(decCx))
												a.openSettingsTab("privacy")
											})
										},
									}
								},
							},
						}
					},
				}},
			}
		},
	}
}
