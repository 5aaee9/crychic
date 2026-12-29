// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/theme"
	"crychic/internal/translation"
)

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
				name := string(m.KeySharedBy)
				a.store.WithRLock(func(st *state.Store) {
					for _, member := range st.Members[m.RoomID] {
						if member.UserID == m.KeySharedBy && member.DisplayName != "" {
							name = locales.UserNameWithID(cx, state.NameBesideUserID(member.DisplayName, member.UserID), name)
							break
						}
					}
				})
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
				if a.rev != nil {
					_ = a.rev.Get()
				}
				if a.store == nil {
					return false
				}
				var unverified bool
				a.store.WithRLock(func(st *state.Store) {
					unverified = accountEncryptionTrust(st.Account) != accountTrustOK
				})
				return unverified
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

func (a *App) messageBody(cx *core.Scope, row *messageRowContent, mediaWidth func() core.Points) core.Node {
	msgAt := row.message
	switch row.pool.kind {
	case chatRowPoolVisualMedia:
		return a.timelinePicture(cx, msgAt, mediaWidth, row.pointerEvents)
	case chatRowPoolGallery:
		if row.displayOnly {
			return a.displayGallery(cx, row)
		}
		return a.inlineGallery(msgAt, row.inThread, row.availableWidth)
	case chatRowPoolFile:
		return a.timelineFileCard(cx, msgAt, row.pointerEvents)
	case chatRowPoolVoiceAudio:
		if row.displayOnly {
			m := msgAt()
			return core.View{
				Style: core.Style{Direction: core.Row, Gap: uiPt(8), AlignItems: core.AlignCenter, Padding: edgesXY(uiPt(12), uiPt(10)), Background: theme.ColorCard, CornerRadius: uiPt(10)},
				Children: []core.Node{
					core.Icon{SVG: lucide.Play(), Style: core.Style{FontSize: uiPt(18), Color: theme.ColorAccent}},
					core.Text{Content: m.MediaFilename, MaxLines: 1, Style: core.Style{Color: theme.ColorText}},
					core.Text{Content: formatMediaDuration(m.MediaDuration), Style: core.Style{Color: theme.ColorTextMuted}},
				},
			}
		}
		return core.Show{
			When: func() bool { return isVoiceMessage(msgAt()) },
			Then: func(cx *core.Scope) core.Node {
				value := a.bindRowTranscription(cx, msgAt)
				return core.Group{
					a.voiceMessageCard(cx, msgAt, value),
					a.messageTranscriptionStatusRow(cx, msgAt, value),
				}
			},
			Else: func(cx *core.Scope) core.Node { return a.audioMessageCard(cx, msgAt) },
		}
	case chatRowPoolLocation:
		return a.messageLocation(cx, row, mediaWidth)
	case chatRowPoolPoll:
		if row.displayOnly {
			poll := msgAt().Poll
			lines := []core.Node{core.Text{TestID: "poll-question", Content: poll.Question, Style: core.Style{FontSize: a.chatTextPt(uiPt(14.5)), FontWeight: core.FontWeightSemibold, Color: theme.ColorText}}}
			for _, ans := range poll.Answers {
				lines = append(lines, core.Text{Content: ans.Text, Style: core.Style{FontSize: a.chatTextPt(uiPt(14.5)), Color: theme.ColorText}})
			}
			return core.View{TestID: "poll-card", Style: core.Style{Gap: uiPt(8), Padding: edgesXY(uiPt(12), uiPt(12)), Background: theme.ColorCard, CornerRadius: uiPt(10)}, Children: lines}
		}
		return a.pollCard(msgAt)
	case chatRowPoolNotice:
		return a.messageNotice(cx, row)
	}
	return nil
}

func (a *App) displayGallery(cx *core.Scope, row *messageRowContent) core.Node {
	m := row.message()
	metrics := galleryLayoutMetrics(a.chatImageScaleFactor(), a.chatTextScaleFactor(), row.availableWidth())
	out := core.View{Style: core.Style{Gap: uiPt(galleryGap), Width: core.Pt(metrics.width)}}
	for start, count := range galleryRows(m.Gallery) {
		line := core.View{Style: core.Style{Gap: uiPt(galleryGap), Direction: core.Row}}
		for i := range max(1, count) {
			item := attachment{parent: m, index: start + i}
			if count == 0 {
				line.Children = append(line.Children, a.attachmentFileContent(cx, item.message, a.chatTextScaleFactor, true, false))
				continue
			}
			line.Children = append(line.Children, a.attachmentPictureTile(cx, func() attachment { return item }, func() core.Points { return metrics.tileH }, true, false, true))
		}
		out.Children = append(out.Children, line)
	}
	return out
}

func (a *App) messageText(cx *core.Scope, row *messageRowContent, metaMode func() trailingMetaMode, richEndsInParagraph *core.Signal[bool], trailingSpacer *core.View) core.Node {
	msgAt := row.message
	var updateTextSelection func(core.TextSelection)
	selectable := core.SelectableOff
	if !row.displayOnly {
		selectable = core.SelectableOn
		updateTextSelection = row.onSelection(row.bodyRef)
	}
	plain := func(bodyCx *core.Scope) core.Node {
		return core.View{
			Ref:             row.bodyRef,
			Selectable:      !row.displayOnly,
			OnTextSelection: updateTextSelection,
			Style: core.Style{
				FlexGrow: 1,
				MinWidth: core.Pt(0),
			},
			Children: []core.Node{
				core.Text{
					TestID: "message-body",
					SpansFunc: func() []core.Span {
						text := timelineMessageBodyText(locales.For(bodyCx), msgAt())
						if cur, ok := row.activeReplacement(); ok {
							text = cur.Text
						}
						runs := []string{text}
						if a.autoSpacing.Get() {
							runs = messageSpacingRuns(text)
						}
						last := len(runs) - 1
						spans := make([]core.Span, len(runs), len(runs)+1)
						for i, run := range runs[:last] {
							spans[i] = a.spacedMessageSpan(run)
						}
						spans[last].Content = runs[last]
						if metaMode() == trailingMetaInline {
							spans = append(spans, core.Span{Attachment: trailingSpacer, Selectable: core.SelectableOff})
						}
						return spans
					},
					Selectable: selectable,
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.Text
						if m := msgAt(); m != nil {
							if m.DecryptionError != "" || m.UnsupportedType != "" || m.Unrenderable {
								c = p.TextSubtle
							}
						}
						return core.Style{
							FlexGrow:       1,
							FontSize:       a.chatTextPt(uiPt(14)),
							LineHeight:     a.chatTextPt(uiPt(21)),
							FontStyle:      noticeFontStyle(msgAt()),
							Color:          c,
							SelectionColor: p.Selection,
							Opacity:        messageBodyOpacity(msgAt()),
						}
					},
				},
			},
		}
	}
	rich := func(cx *core.Scope) core.Node {
		var cachedDocReady bool
		var cachedDocFormatted, cachedDocSpacing bool
		var cachedDocSrc string
		var cachedDocEmote string
		var cachedDocActor emoteActor
		var cachedDocBG, cachedDocText core.Color
		var cachedDoc textview.Document
		document := func() textview.Document {
			m := msgAt()
			if m == nil {
				return textview.Document{}
			}
			formatted := isFormattedMessage(m)
			src := PMPMessageBody(m)
			if formatted {
				src = PMPMessageFormattedBody(m)
			}
			if cur, ok := row.activeReplacement(); ok {
				formatted = cur.Format == translation.TextHTML
				src = cur.Text
			}
			emote := ""
			var actor emoteActor
			if isEmoteMessage(m) {
				emote = locales.MsgEmote(cx, pillTokenA, emoteActionToken)
				actor = messageEmoteActor(locales.For(cx), m)
			}
			p := a.roles()
			spacing := a.autoSpacing.Get()
			if !cachedDocReady || cachedDocSpacing != spacing || cachedDocFormatted != formatted || cachedDocSrc != src || cachedDocEmote != emote || cachedDocActor != actor ||
				cachedDocBG != p.View || cachedDocText != p.Text {
				cachedDoc = messageBodyDocument(src, formatted, spacing, p.View, p.Text)
				if emote != "" {
					cachedDoc = emoteDocument(emote, actor, cachedDoc)
				}
				cachedDocReady = true
				cachedDocFormatted, cachedDocSpacing = formatted, spacing
				cachedDocSrc = src
				cachedDocEmote = emote
				cachedDocActor = actor
				cachedDocBG, cachedDocText = p.View, p.Text
			}
			endsInPara := documentEndsInParagraph(cachedDoc)
			if richEndsInParagraph.GetUntracked() != endsInPara {
				richEndsInParagraph.Set(endsInPara)
			}
			if endsInPara && metaMode() == trailingMetaInline {
				return appendTrailingSpacer(cachedDoc)
			}
			return cachedDoc
		}
		var body core.Node
		if row.displayOnly {
			body = textview.TextView{
				TestID:            "message-body",
				DocumentFunc:      document,
				Highlighter:       row.highlighter,
				CodeBlockMaxLines: messageCodeBlockMaxLines,
				StyleOf: func(part textview.Part) core.Style {
					return a.messageTextViewStyle(part, msgAt(), a.chatTextScaleFactor())
				},
				CustomSpan: func(c textview.Custom) core.Span {
					switch c.Name {
					case trailingSpacerCustomName:
						return core.Span{Attachment: trailingSpacer, Selectable: core.SelectableOff}
					case "mx_image", "mx_emoticon":
						return a.inlineImageSpan(cx, c, msgAt, a.chatTextScaleFactor)
					case "spaced_text":
						return a.spacedMessageSpan(c.Text)
					case "link":
						label := c.Text
						if label == "" {
							label = c.Attributes["url"]
						}
						return core.Span{Content: label, Style: core.Style{Color: theme.ColorAccent, TextDecoration: core.TextDecorationUnderline}}
					default:
						return a.previewCustomSpan(c, uiPt(16), nil)
					}
				},
			}
		} else {
			body = a.richTextView(cx, richTextViewOptions{
				TestID:       "message-body",
				DocumentFunc: document,
				MsgAt:        msgAt,
				HoveredLink:  row.hoveredLink,
				CustomSpan: func(c textview.Custom) (core.Span, bool) {
					if c.Name == trailingSpacerCustomName {
						return core.Span{Attachment: trailingSpacer, Selectable: core.SelectableOff}, true
					}
					return core.Span{}, false
				},
				OnTextSelection: updateTextSelection,
				OnLinkPress: func(ev textview.LinkPressEvent) {
					if a.hasSelectedMessagesUntracked() {
						if m := msgAt(); m != nil && m.EventID != "" {
							a.toggleMessageSelection(m.EventID)
						}
						return
					}
					if core.CheckLinkURL(ev.URL) == nil {
						cx.OpenURL(ev.URL, nil)
					}
				},
				Highlighter: row.highlighter,
				TextScale:   a.chatTextScaleFactor,
			})
		}
		return core.View{
			Ref:      row.bodyRef,
			Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
			Children: []core.Node{body},
		}
	}
	switch row.pool.kind {
	case chatRowPoolRichText:
		return rich(cx)
	case chatRowPoolPlainText:
		if row.displayOnly {
			return plain(cx)
		}
		// A translated replacement can introduce markup without changing the source row's pool.
		return core.Show{When: func() bool { return row.usesRichBody(msgAt()) }, Then: rich, Else: plain}
	case chatRowPoolLocation, chatRowPoolPoll:
		return nil
	}
	return core.Show{
		When: func() bool { return showMessageBodyText(msgAt()) },
		Then: func(*core.Scope) core.Node {
			return core.Show{
				When: func() bool { return row.usesRichBody(msgAt()) },
				Then: rich,
				Else: func(*core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							m := msgAt()
							return m != nil && (m.IsIgnored || m.IsRedacted)
						},
						Then: func(redCx *core.Scope) core.Node {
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
							var redactorPill, senderPill core.Node
							if !row.displayOnly {
								redactorPill = a.adwUserPill(redCx, adwUserPillOptions{
									TextScale: a.chatTextScaleFactor,
									UserID: func() id.UserID {
										if m := msgAt(); m != nil {
											return m.RedactedBySender
										}
										return ""
									},
									RoomID: msgRoomIDFn,
									FallbackName: func() string {
										if m := msgAt(); m != nil {
											return m.RedactedByName
										}
										return ""
									},
								})
								senderPill = a.adwUserPill(redCx, adwUserPillOptions{
									TextScale: a.chatTextScaleFactor,
									UserID:    senderIDFn,
									RoomID:    msgRoomIDFn,
									FallbackName: func() string {
										if m := msgAt(); m != nil {
											return m.DisplayAccount().DisplayName()
										}
										return ""
									},
								})
							}
							return core.View{
								Style: core.Style{
									FlexGrow:   1,
									MinWidth:   core.Pt(0),
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        uiPt(6),
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if m := msgAt(); m != nil && m.IsIgnored {
												return lucide.EyeOff()
											}
											return lucide.Trash()
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   a.chatTextPt(uiPt(13)),
												Color:      a.roles().TextSubtle,
												FlexShrink: core.NoShrink,
											}
										},
									},
									core.Text{
										SpansFunc: func() []core.Span {
											if m := msgAt(); m != nil && m.IsIgnored {
												return []core.Span{{Content: locales.MsgIgnored(redCx)}}
											}
											return buildRedactedSpans(locales.For(redCx), msgAt(), redactorPill, senderPill)
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:   1,
												MinWidth:   core.Pt(0),
												FontSize:   a.chatTextPt(uiPt(13.5)),
												LineHeight: a.chatTextPt(uiPt(20)),
												FontStyle:  core.FontStyleItalic,
												Color:      a.roles().TextSubtle,
											}
										},
									},
								},
							}
						},
						Else: plain,
					}
				},
			}
		},
	}
}

func (a *App) messageLocation(cx *core.Scope, row *messageRowContent, mediaWidth func() core.Points) core.Node {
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
	openMap := func() {
		if m := msgAt(); isLocationMessage(m) {
			cx.OpenURL(locationMapURL(m.Location), nil)
		}
	}
	isSelf := func() bool {
		m := msgAt()
		return isLocationMessage(m) && m.Location.Self
	}
	var senderPill core.Node
	if !row.displayOnly {
		senderPill = a.adwUserPill(cx, adwUserPillOptions{
			TextScale: a.chatTextScaleFactor,
			UserID:    senderIDFn,
			RoomID:    msgRoomIDFn,
			FallbackName: func() string {
				if m := msgAt(); m != nil {
					return m.DisplayAccount().DisplayName()
				}
				return ""
			},
			TestID: "location-sender-pill",
		})
	}
	title := func() string {
		m := msgAt()
		if !isLocationMessage(m) {
			return ""
		}
		if m.Location.Self {
			name := m.DisplayAccount().DisplayName()
			if name == "" {
				name = string(m.Sender)
			}
			return locales.MsgLocationOfUser(cx, name)
		}
		if m.Location.Description != "" {
			return m.Location.Description
		}
		return locales.MsgLocation(cx)
	}
	thumbNode := core.Show{
		When: func() bool {
			m := msgAt()
			return isLocationMessage(m) && m.Location.ThumbMXC != ""
		},
		Then: func(cx *core.Scope) core.Node {
			picture := a.trackMedia(cx, func() media.Ref {
				m := msgAt()
				if !isLocationMessage(m) || m.Location.ThumbMXC == "" || !a.mediaShown(m) {
					return media.Ref{}
				}
				loc := m.Location
				return media.Ref{MXC: loc.ThumbMXC, File: loc.ThumbFile, MIME: loc.ThumbMime, Use: media.Inline, Size: inlineImageMaxEdge}
			}, nil)
			view := a.attachmentPicture(cx, msgAt, picture, openMap, func() string {
				return locales.MsgLocationOpenMapLabel(cx, title())
			}, false)
			view.StyleFunc = func() core.Style {
				w, h := uiPt(core.Points(240)), uiPt(core.Points(160))
				if m := msgAt(); isLocationMessage(m) {
					w, h = inlineImageBoxSizeScaled(m.Location.ThumbWidth, m.Location.ThumbHeight, false, a.chatImageScaleFactor(), mediaWidth())
				}
				p := a.roles()
				return core.Style{
					Width:          core.Pt(w),
					Height:         core.Pt(h),
					Margin:         core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
					CornerRadius:   uiPt(10),
					Overflow:       core.Hidden,
					Background:     p.Card,
					BorderWidth:    1,
					BorderColor:    p.Border,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				}
			}
			return view
		},
	}
	subtitle := func() string {
		m := msgAt()
		if !isLocationMessage(m) {
			return ""
		}
		if m.Location.Self && m.Location.Description != "" {
			return locales.MsgLocationDescriptionCoordinates(cx, m.Location.Description, formatCoordinates(m.Location))
		}
		return formatCoordinates(m.Location)
	}
	card := core.View{
		LabelFunc: func() string { return locales.MsgLocationOpenMapLabel(cx, title()) },
		Tooltip:   a.tooltipFunc(func() string { return locales.MsgLocationOpenMap(cx) }),
		OnPress:   func(core.PressEvent) { openMap() },
		StyleFunc: func() core.Style {
			return core.Style{
				MaxWidth:      core.Pt(uiPt(360)),
				Direction:     core.Row,
				AlignItems:    core.AlignCenter,
				Gap:           uiPt(10),
				Padding:       edgesXY(uiPt(11), uiPt(9)),
				Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
				CornerRadius:  uiPt(10),
				Background:    theme.ColorCard,
				BorderWidth:   1,
				BorderColor:   theme.ColorBorder,
				Hover:         &core.Style{Background: theme.ColorHover},
				PointerEvents: row.pointerEvents(),
			}
		},
		Children: []core.Node{
			core.Show{
				When: isSelf,
				Then: func(cx *core.Scope) core.Node {
					return a.adwAvatar(
						cx,
						func() id.ContentURIString {
							if m := msgAt(); m != nil {
								return m.DisplayAccount().Avatar()
							}
							return ""
						},
						func() string {
							if m := msgAt(); m != nil {
								return m.DisplayAccount().Abbr()
							}
							return ""
						},
						func() int {
							if m := msgAt(); m != nil {
								return m.DisplayAccount().ColorIndex()
							}
							return 0
						},
						uiPt(36), uiPt(999), uiPt(14),
					)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pt(uiPt(36)),
							Height:         core.Pt(uiPt(36)),
							CornerRadius:   uiPt(8),
							Background:     theme.ColorHover,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Icon{
								SVG:   lucide.MapPin(),
								Style: core.Style{FontSize: uiPt(17), Color: theme.ColorTextSecondary},
							},
						},
					}
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							if isSelf() && senderPill != nil {
								return spliceTemplateSpans(locales.MsgLocationOfUser(cx, pillTokenA), pillSlot{Token: pillTokenA, Text: title(), Pill: senderPill})
							}
							return []core.Span{{Content: title()}}
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   a.chatTextPt(uiPt(13.5)),
								LineHeight: a.chatTextPt(uiPt(20)),
								FontWeight: core.FontWeightSemibold,
								Color:      a.roles().Text,
							}
						},
					},
					core.Text{
						ContentFunc: subtitle,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), Color: a.roles().TextMuted}
						},
					},
				},
			},
			core.View{
				Style: core.Style{
					Width:          core.Pt(uiPt(28)),
					Height:         core.Pt(uiPt(28)),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Icon{
						SVG:   lucide.FolderOpen(),
						Style: core.Style{FontSize: uiPt(15), Color: theme.ColorTextSecondary},
					},
				},
			},
		},
	}
	return core.View{
		Style:    core.Style{AlignSelf: core.AlignStart},
		Children: []core.Node{thumbNode, card},
	}
}

func (a *App) messageNotice(cx *core.Scope, row *messageRowContent) core.Node {
	msgAt := row.message
	serverNoticeAt := func() *state.ServerNotice {
		m := msgAt()
		if m == nil || m.IsRedacted || m.ServerNotice == nil || !a.isServerNoticeRoom(m.RoomID) {
			return nil
		}
		return m.ServerNotice
	}
	serverNoticeLimit := func() string {
		limit, _ := serverNoticeCard(locales.For(cx), serverNoticeAt())
		return limit
	}
	serverNoticeContact := func() string {
		_, contact := serverNoticeCard(locales.For(cx), serverNoticeAt())
		return contact
	}
	return core.Show{
		When: func() bool { return serverNoticeLimit() != "" || serverNoticeContact() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "server-notice-card",
				StyleFunc: func() core.Style {
					return core.Style{
						MaxWidth:      core.Pt(uiPt(360)),
						Padding:       edgesXY(uiPt(4), uiPt(4)),
						Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
						CornerRadius:  uiPt(10),
						Background:    theme.ColorCard,
						BorderWidth:   1,
						BorderColor:   theme.ColorBorder,
						PointerEvents: row.pointerEvents(),
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return serverNoticeLimit() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(10), Padding: edgesXY(uiPt(7), uiPt(7))},
								Children: []core.Node{
									core.Icon{
										SVG:   lucide.TriangleAlert(),
										Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
									},
									core.Text{
										ContentFunc: serverNoticeLimit,
										StyleFunc: func() core.Style {
											return core.Style{FlexShrink: core.Shrink(1), FontSize: a.chatTextPt(uiPt(13.5)), FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
										},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return serverNoticeContact() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID:    "server-notice-contact",
								LabelFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
								Tooltip:   a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), serverNoticeContact()) }),
								OnPress: func(core.PressEvent) {
									if u := serverNoticeContact(); u != "" {
										cx.OpenURL(u, nil)
									}
								},
								Style: core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          uiPt(10),
									Padding:      edgesXY(uiPt(7), uiPt(7)),
									CornerRadius: uiPt(7),
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: theme.ColorHover},
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if strings.HasPrefix(strings.ToLower(serverNoticeContact()), "mailto:") {
												return lucide.Mail()
											}
											return lucide.ExternalLink()
										},
										Style: core.Style{FontSize: uiPt(16), Color: theme.ColorTextSecondary},
									},
									core.Text{
										ContentFunc: func() string { return locales.MsgServerNoticeContactAdmin(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FlexShrink: core.Shrink(1), FontSize: a.chatTextPt(uiPt(13.5)), Color: a.roles().Accent}
										},
									},
								},
							}
						},
					},
				},
			}
		},
	}
}
