// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
	"crychic/internal/translation"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/mobile"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"
)

// inlineMediaRadius is the corner radius of a picture in the timeline.
const inlineMediaRadius core.Points = 10

// messageRow renders one timeline row bound solely to its per-row snapshot
// signal. onHeadBodyLayout hears where a group head row's body, which its
// avatar aligns to, starts below any reply preview.
func (a *App) messageRow(cx *core.Scope, slot *chatRowSlot, highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	availableWidth := func() core.Points {
		if slot.viewportW == nil {
			return 0
		}
		return messageContentWidth(slot.viewportW.Get())
	}
	rowBoxLayout := func() chatRowBox {
		if slot.viewportW == nil {
			p := uiPt(messageRowPadLeft)
			return chatRowBox{padL: p, padR: p}
		}
		return chatRowBoxLayout(slot.viewportW.Get())
	}
	snapAt := slot.get
	msgAt := func() *state.Message { return snapAt().Msg }
	switch slot.getUntracked().Kind {
	case chatRowStatus, chatRowStatusGroup:
		return a.statusMessageRow(cx, snapAt)
	case chatRowIgnored:
		return a.ignoredMessageRow(cx, snapAt)
	case chatRowUnreadDivider:
		return a.unreadDividerRow(cx)
	case chatRowDayDivider:
		return a.dayDividerRow(cx, func() int64 { return snapAt().Day })
	}
	isCompact := func() bool { return snapAt().Compact }
	transValue := a.bindRowTranslation(cx, msgAt)
	transcribeValue := a.bindRowTranscription(cx, msgAt)
	rowReplaceTranslation := func() (messageTranslation, bool) {
		if a.translationPrefs == nil || !a.translationPrefs.Get().Enabled || a.translationDisplayMode() != config.TranslationDisplayReplace {
			return messageTranslation{}, false
		}
		m := msgAt()
		if m == nil || m.IsIgnored || m.IsRedacted || m.DecryptionError != "" || m.IsPending || !showMessageBodyText(m) {
			return messageTranslation{}, false
		}
		cur := transValue()
		if cur.Loading || cur.Err != nil || cur.Text == "" || !translationMatches(cur, m, a.translationLanguages(cx, m)) {
			return messageTranslation{}, false
		}
		return cur, true
	}
	activeReplacement := func() (messageTranslation, bool) {
		cur, ok := rowReplaceTranslation()
		if !ok || cur.Hidden {
			return messageTranslation{}, false
		}
		return cur, true
	}
	translatedBadgeState := func(inBody bool) (visible, showingTranslation bool) {
		cur, ok := rowReplaceTranslation()
		if !ok {
			return false, false
		}
		m := msgAt()
		if (isCompact() || emoteReplacesHeader(m)) != inBody {
			return false, false
		}
		if cur.Hidden && !a.isRoomTranslationActive(m.RoomID) {
			return false, false
		}
		return true, !cur.Hidden
	}
	translatedBadge := func(inBody bool) core.Node {
		return core.View{
			Role: core.RoleButton,
			LabelFunc: func() string {
				if _, showing := translatedBadgeState(inBody); showing {
					return locales.TranslationShowOriginal(cx)
				}
				return locales.TranslationShowTranslation(cx)
			},
			Tooltip: a.tooltipFunc(func() string {
				if _, showing := translatedBadgeState(inBody); showing {
					return locales.TranslationShowOriginal(cx)
				}
				return locales.TranslationShowTranslation(cx)
			}),
			OnPress: func(core.PressEvent) {
				if _, showing := translatedBadgeState(inBody); showing {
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
						if _, showing := translatedBadgeState(inBody); showing {
							c = p.TextSecondary
						}
						return core.Style{FontSize: a.chatTextPt(uiPt(12)), Color: c}
					},
				},
			},
		}
	}
	threadAt := func() *state.ThreadSummary { return snapAt().Thread }
	threadUnreadAt := func() state.UnreadCounts { return snapAt().ThreadUnread }

	retrySendAction := func() { a.retryFailedMessage(msgAt()) }
	cancelSendAction := func() { a.cancelSending(msgAt()) }
	rerequestKeyAction := func() { a.rerequestMessageKey(msgAt()) }

	updatingAt := func() bool {
		m := msgAt()
		return m != nil && (a.messageOpRunning(pinOp(m.EventID)) || a.messageOpRunning(editOp(m.EventID)))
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

	sendErrorBar := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != "" && !m.IsRedacted
		},
		Then: func(errCx *core.Scope) core.Node {
			actionChip := func(icon func() *core.SVG, label func() string, destructive bool, busy func() bool, onPress func()) core.Node {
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
					LabelFunc: label,
					Role:      core.RoleButton,
					OnPress:   func(core.PressEvent) { onPress() },
					StyleFunc: func() core.Style {
						p := a.roles()
						return core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          uiPt(4),
							Padding:      edgesXY(uiPt(8), uiPt(3)),
							CornerRadius: uiPt(6),
							Background:   p.Fill,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.FillStrong},
						}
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
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(8),
					Margin:     core.Edges{Top: uiPt(4)},
				},
				Children: []core.Node{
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
					actionChip(lucide.RotateCw, func() string { return locales.MsgRetry(errCx) }, false, func() bool {
						m := msgAt()
						return m != nil && a.messageOpRunning(resendOp(m.EventID))
					}, retrySendAction),
					actionChip(lucide.X, func() string { return locales.CommonCancel(errCx) }, true, nil, cancelSendAction),
				},
			}
		},
	}

	decryptRetryBar := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && !m.IsRedacted && m.DecryptionError != "" && (canRerequestKey(m) || !a.isGuestAccount())
		},
		Then: func(decCx *core.Scope) core.Node {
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
			chipStyle := func() core.Style {
				p := a.roles()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          uiPt(4),
					Padding:      edgesXY(uiPt(8), uiPt(3)),
					CornerRadius: uiPt(6),
					Background:   p.Fill,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.FillStrong},
				}
			}
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					Wrap:       core.Wrap,
					AlignItems: core.AlignCenter,
					Gap:        uiPt(6),
					Margin:     core.Edges{Top: uiPt(4)},
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return canRerequestKey(msgAt()) },
						Then: func(decCx *core.Scope) core.Node {
							return core.View{
								TestID:    "message-rerequest-key",
								LabelFunc: func() string { return locales.MsgRerequestKey(decCx) },
								Role:      core.RoleButton,
								OnPress:   func(core.PressEvent) { rerequestKeyAction() },
								StyleFunc: chipStyle,
								Children: []core.Node{
									core.Show{
										When: func() bool {
											m := msgAt()
											return m != nil && a.messageOpRunning(rerequestKeyOp(m.EventID))
										},
										Then: func(*core.Scope) core.Node {
											return nsui.Spinner{Size: uiPt(11.5), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().Text }}
										},
										Else: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.RotateCw(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), Color: a.roles().Text, FlexShrink: core.NoShrink}
												},
											}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.MsgRerequestKey(decCx) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
										},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { return !a.isGuestAccount() },
						Then: func(decCx *core.Scope) core.Node {
							return core.Show{
								When: unverifiedDevice,
								Then: func(decCx *core.Scope) core.Node {
									return core.View{
										TestID:    "message-decrypt-verify",
										LabelFunc: func() string { return locales.VerifyThisDeviceTitle(decCx) },
										Role:      core.RoleButton,
										OnPress: func(core.PressEvent) {
											a.settingsReveal.Set(locales.SettingsSecurityMatrixEncryption(decCx))
											a.openSettingsTab("privacy")
										},
										StyleFunc: chipStyle,
										Children: []core.Node{
											core.Icon{
												SVG: lucide.Shield(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), Color: a.roles().Text, FlexShrink: core.NoShrink}
												},
											},
											core.Text{
												ContentFunc: func() string { return locales.VerifyThisDeviceTitle(decCx) },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
												},
											},
										},
									}
								},
								Else: func(decCx *core.Scope) core.Node {
									return core.View{
										TestID:    "message-decrypt-recovery",
										LabelFunc: func() string { return locales.MsgDecryptKeyRecovery(decCx) },
										Role:      core.RoleButton,
										OnPress: func(core.PressEvent) {
											a.settingsReveal.Set(locales.SettingsSecurityGroupRecovery(decCx))
											a.openSettingsTab("privacy")
										},
										StyleFunc: chipStyle,
										Children: []core.Node{
											core.Icon{
												SVG: lucide.KeyRound(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), Color: a.roles().Text, FlexShrink: core.NoShrink}
												},
											},
											core.Text{
												ContentFunc: func() string { return locales.MsgDecryptKeyRecovery(decCx) },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: a.chatTextPt(uiPt(11.5)), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
												},
											},
										},
									}
								},
							}
						},
					},
				},
			}
		},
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
	sharedKeyBadge := func(inBody bool) core.Node {
		return core.Show{When: func() bool {
			m := msgAt()
			return m != nil && m.KeySharedBy != "" && !m.IsRedacted && (isCompact() || emoteReplacesHeader(m)) == inBody
		}, Then: func(cx *core.Scope) core.Node {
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
		}}
	}
	showSenderTrust := func(inBody bool) bool {
		m := msgAt()
		return m != nil && m.SenderTrustWarning != state.NoTrustWarning && !m.IsRedacted && (isCompact() || emoteReplacesHeader(m)) == inBody
	}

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
	senderPowerLevel := core.NewMemo(cx, func() int {
		m := msgAt()
		if m == nil || m.RoomID == "" || m.Sender == "" {
			return 0
		}
		_ = a.rev.Get()
		var pl int
		a.store.WithRLock(func(st *state.Store) {
			if r := st.TimelineRoomLocked(m.RoomID); r == nil || r.DMUserID != "" {
				return
			}
			for _, mem := range st.Members[m.RoomID] {
				if mem.UserID == m.Sender {
					pl = mem.PowerLevel
					return
				}
			}
		})
		return pl
	})

	const maxReceipts = maxVisibleReceipts

	visibleReceipts := func() []state.Receipt {
		m := msgAt()
		if m == nil || len(m.Receipts) == 0 {
			return nil
		}
		if len(m.Receipts) > maxReceipts {
			return m.Receipts[:maxReceipts]
		}
		return m.Receipts
	}

	reactionsFn := func() []state.Reaction {
		m := msgAt()
		if m == nil || m.IsIgnored {
			return nil
		}
		return a.withPendingReactions(m.EventID, m.Reactions)
	}

	forwardNode := a.forwardAttribution(msgAt)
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
			if slot.inThread {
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

	replyNode := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.ReplyTo != nil
		},
		Then: func(cx *core.Scope) core.Node {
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
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Width:       core.Pt(uiPt(22)),
								Height:      core.Pt(uiPt(10)),
								Borders:     core.Edges{Left: uiPt(2), Top: uiPt(2)},
								BorderColor: p.FillStrong,
								CornerRadii: core.Corners{TopLeft: uiPt(7)},
								Margin:      core.Edges{Top: uiPt(5)},
								FlexShrink:  core.NoShrink,
							}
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
									Animated:   &core.AnimatedStyle{TranslateX: swipe.TranslateX},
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
															if slot.inThread {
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
													if !slot.inThread {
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
												a.richPreviewTextView(
													func() (textview.Document, []state.PreviewThumb) {
														m := msgAt()
														if m == nil || m.ReplyTo == nil {
															return textview.Document{}, nil
														}
														p := a.roles()
														return a.replyPreviewDoc(locales.For(cx), m.RoomID, m.ReplyTo, p.View, p.TextMuted)
													},
													1,
													func() core.Style {
														return core.Style{
															FlexGrow: 1,
															MinWidth: core.Pt(0),
															FontSize: a.chatTextPt(uiPt(12.5)),
															Color:    a.roles().TextMuted,
														}
													},
													uiPt(16),
												),
											},
										},
										func() (*state.Message, bool) {
											if m := msgAt(); m != nil && m.ReplyTo != nil {
												return a.resolveReplyTargetMessage(m.RoomID, m.ReplyTo)
											}
											return nil, false
										},
										func() id.EventID {
											if slot.inThread {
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
							swipeLeftFade(),
						},
					},
				},
			}
		},
	}

	receiptsStack := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.Each(visibleReceipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, idxFn func() int) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.roles()
						marginLeft := core.Points(0)
						if idxFn() > 0 {
							marginLeft = uiPt(-4)
						}
						return core.Style{
							Width:        core.Pt(uiPt(17)),
							Height:       core.Pt(uiPt(17)),
							CornerRadius: uiPt(999),
							BorderWidth:  uiPt(1.5),
							BorderColor:  p.View,
							Margin:       core.Edges{Left: marginLeft},
							Overflow:     core.Hidden,
						}
					},
					Children: []core.Node{
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return item().AvatarMXC },
							func() string { return item().Abbr },
							func() int { return item().ColorIndex },
							uiPt(14), uiPt(999), uiPt(8.5),
						),
					},
				}
			}),
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && len(m.Receipts) > maxReceipts
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Height:         core.Pt(max(uiPt(17), a.chatTextPt(uiPt(17)))),
								Padding:        edgesXY(uiPt(5), 0),
								Margin:         core.Edges{Left: uiPt(3)},
								CornerRadius:   uiPt(999),
								Background:     p.Card,
								BorderWidth:    1,
								BorderColor:    p.Border,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil && len(m.Receipts) > maxReceipts {
										return fmt.Sprintf("+%d", len(m.Receipts)-maxReceipts)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.roles().TextMuted,
										FontSize:   a.chatTextPt(uiPt(10)),
										FontWeight: core.FontWeightSemibold,
									}
								},
							},
						},
					}
				},
			},
		},
	}
	showTrailingMeta := func() bool {
		m := msgAt()
		if m == nil {
			return false
		}
		if len(m.Receipts) > 0 {
			return true
		}
		if isCompact() && ((m.IsPending && m.SendError == "" && !m.IsRedacted) || updatingAt() || (m.IsEdited && !m.IsRedacted)) {
			return true
		}
		if m.KeySharedBy != "" && !m.IsRedacted && (isCompact() || emoteReplacesHeader(m)) {
			return true
		}
		if showSenderTrust(true) {
			return true
		}
		if vis, _ := translatedBadgeState(true); vis {
			return true
		}
		return false
	}
	trailingMetaSize := core.NewSignal(cx, core.Size{})
	richEndsInParagraph := core.NewSignal(cx, true)
	usesRichBody := func(m *state.Message) bool {
		if cur, ok := activeReplacement(); ok {
			return isEmoteMessage(m) || cur.Format == translation.TextHTML || plainTextHasLink(cur.Text)
		}
		return usesRichMessageBody(m)
	}
	trailingMetaWidth := func() core.Points {
		if w := trailingMetaSize.Get().Width; w > 0 {
			return w
		}
		return estimateTrailingMetaWidth(msgAt(), isCompact())
	}
	trailingMetaHeight := func() core.Points {
		if h := trailingMetaSize.Get().Height; h > 0 {
			return h
		}
		return max(uiPt(21), a.chatTextPt(uiPt(21)))
	}
	linkPreviewNode, linkPreviewVisible := a.linkPreviewCard(cx, msgAt)
	showBodyTrailingMeta := func() bool {
		return showTrailingMeta() && len(reactionsFn()) == 0 && !linkPreviewVisible()
	}
	showLinkPreviewTrailingMeta := func() bool {
		return showTrailingMeta() && len(reactionsFn()) == 0 && linkPreviewVisible()
	}
	metaMode := func() trailingMetaMode {
		if !showBodyTrailingMeta() {
			return trailingMetaBeside
		}
		m := msgAt()
		if m != nil && showMessageBodyText(m) && !m.IsIgnored && !m.IsRedacted {
			if !usesRichBody(m) || richEndsInParagraph.Get() {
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
		receiptsRow := a.readReceiptsPopover(tcx, msgAt, receiptsStack)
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
					PointerEvents: a.messageContentPointerEvents(),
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
				core.Show{
					When: func() bool {
						m := msgAt()
						return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted && isCompact()
					},
					Then: func(*core.Scope) core.Node {
						return sendingBadge(false)
					},
				},
				core.Show{When: func() bool { return updatingAt() && isCompact() }, Then: updatingBadge},
				core.Show{
					When: func() bool {
						m := msgAt()
						return m != nil && m.IsEdited && !m.IsRedacted && isCompact()
					},
					Then: func(*core.Scope) core.Node {
						return editedBadge()
					},
				},
				sharedKeyBadge(true),
				core.Show{
					When: func() bool { return showSenderTrust(true) },
					Then: func(*core.Scope) core.Node {
						return senderTrustBadge()
					},
				},
				core.Show{
					When: func() bool { vis, _ := translatedBadgeState(true); return vis },
					Then: func(*core.Scope) core.Node {
						return translatedBadge(true)
					},
				},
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

	const (
		customReactionMaxEdge = 64
		reactionPillMaxWidth  = core.Points(180)
	)
	reactionsRow := core.Show{
		When: func() bool { return len(reactionsFn()) > 0 },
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
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: []core.Node{
					core.Each(reactionsFn, func(r state.Reaction) string { return r.Key }, func(cx *core.Scope, item func() state.Reaction, _ func() int) core.Node {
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
										return m != nil && a.messageOpRunning(reactionOp(m.EventID, item().Key))
									},
									Then: func(*core.Scope) core.Node {
										return nsui.Spinner{Size: uiPt(10), LineWidth: uiPt(1.5), Tint: func() core.Color { return a.roles().TextSecondary }}
									},
									Else: func(*core.Scope) core.Node { return reactionCount },
								},
							},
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
								Children: []core.Node{buildTrailingMeta(tcx, nil)},
							}
						},
					},
				},
			}
		},
	}

	// Inline image, sticker or video thumbnail block (zero layout shift via
	// precomputed aspect-ratio box)
	contentWidth := core.NewSignal(cx, core.Points(0))
	isInlineMedia := func(m *state.Message) bool { return isImageMessage(m) || isVideoMessage(m) }
	inlineImageNode := core.Show{
		When: func() bool { return isInlineMedia(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			shown := func() bool { return a.mediaShown(msgAt()) }
			picture := a.trackMedia(cx, func() media.Ref {
				m := msgAt()
				if !isInlineMedia(m) || !a.mediaShown(m) {
					return media.Ref{}
				}
				return media.MessageMediaRef(m, inlineImageMaxEdge)
			}, nil)

			boxSize := func() (core.Points, core.Points) {
				m := msgAt()
				if m == nil {
					return uiPt(core.Points(240)), uiPt(core.Points(160))
				}
				avail := availableWidth()
				if colW := contentWidth.Get(); colW > 0 && (avail == 0 || colW < avail) {
					avail = colW
				}
				return inlineImageBoxSizeScaled(m.MediaWidth, m.MediaHeight, m.IsSticker, a.chatImageScaleFactor(), avail)
			}
			// The file size shows until the picture does, so people know
			// what a hidden or still loading picture will cost to fetch.
			showSize := func() bool {
				m := msgAt()
				if m == nil || m.IsSticker || m.MediaSize <= 0 || picture.Shown() {
					return false
				}
				_, h := boxSize()
				return h >= uiPt(core.Points(mediaSizeBadgeMinHeight))
			}

			var mediaRef core.Ref
			return core.View{
				TestID: "message-media",
				Ref:    &mediaRef,
				LabelFunc: func() string {
					if !shown() {
						return locales.MediaShowHidden(cx)
					}
					if picture.Failed() {
						return locales.CommonRetry(cx)
					}
					m := msgAt()
					switch {
					case m != nil && m.IsSticker:
						return locales.MsgViewStickerLabel(cx)
					case isVideoMessage(m):
						return locales.AttachPlayVideoLabel(cx)
					}
					return locales.AttachViewImageLabel(cx)
				},
				OnPress: func(core.PressEvent) {
					m := msgAt()
					if !isInlineMedia(m) {
						return
					}
					if !a.mediaShown(m) {
						a.revealMedia(m)
						return
					}
					if picture.Failed() {
						picture.Retry()
						return
					}
					a.openLightboxFrom(cx, lightboxTargetFromMessage(m), &mediaRef, 0, uiPt(inlineMediaRadius))
				},
				StyleFunc: func() core.Style {
					p := a.roles()
					m := msgAt()
					w, h := boxSize()
					bg := p.Card
					bw := core.Points(1)
					if m != nil && m.IsSticker && shown() {
						bg = core.Transparent
						bw = 0
					}
					return core.Style{
						AlignSelf:      core.AlignStart,
						Width:          core.Pt(w),
						Height:         core.Pt(h),
						Margin:         core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
						Position:       core.Relative,
						CornerRadius:   uiPt(inlineMediaRadius),
						Overflow:       core.Hidden,
						Background:     bg,
						BorderWidth:    bw,
						BorderColor:    p.Border,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						PointerEvents:  a.messageContentPointerEvents(),
					}
				},
				Children: []core.Node{
					core.Show{
						When: shown,
						Then: func(*core.Scope) core.Node {
							return picture.View(mediaViewSpec{
								Fit:   core.Contain,
								Style: fillBox,
								Backdrop: func() bool {
									m := msgAt()
									return m != nil && !m.IsSticker
								},
								Loading: func(*core.Scope) core.Node {
									return picture.LoadingRing(uiPt(20), uiPt(2), func() core.Color { return a.roles().TextSubtle })
								},
								Failed:      a.mediaFailedIcon(uiPt(16)),
								Placeholder: a.mediaPlaceholder(msgAt),
							})
						},
						Else: a.hiddenMediaPlaceholder,
					},
					core.Show{
						When: func() bool { return shown() && isVideoMessage(msgAt()) },
						Then: func(*core.Scope) core.Node {
							return a.videoBadges(func() time.Duration {
								if m := msgAt(); m != nil {
									return m.MediaDuration
								}
								return 0
							}, uiPt(44))
						},
					},
					core.Show{
						When: showSize,
						Then: func(*core.Scope) core.Node {
							return a.mediaSizeBadge(func() int64 {
								if m := msgAt(); m != nil {
									return m.MediaSize
								}
								return 0
							})
						},
					},
				},
			}
		},
	}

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
	serverNoticeNode := core.Show{
		When: func() bool { return serverNoticeLimit() != "" || serverNoticeContact() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "server-notice-card",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						MaxWidth:      core.Pt(uiPt(360)),
						Padding:       edgesXY(uiPt(4), uiPt(4)),
						Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
						CornerRadius:  uiPt(10),
						Background:    p.Card,
						BorderWidth:   1,
						BorderColor:   p.Border,
						PointerEvents: a.messageContentPointerEvents(),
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
										SVG: lucide.TriangleAlert(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
										},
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
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          uiPt(10),
										Padding:      edgesXY(uiPt(7), uiPt(7)),
										CornerRadius: uiPt(7),
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Hover},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVGFunc: func() *core.SVG {
											if strings.HasPrefix(strings.ToLower(serverNoticeContact()), "mailto:") {
												return lucide.Mail()
											}
											return lucide.ExternalLink()
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(16), Color: a.roles().TextSecondary}
										},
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

	locationNode := core.Show{
		When: func() bool { return isLocationMessage(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			openMap := func() {
				if m := msgAt(); isLocationMessage(m) {
					cx.OpenURL(locationMapURL(m.Location), nil)
				}
			}
			isSelf := func() bool {
				m := msgAt()
				return isLocationMessage(m) && m.Location.Self
			}
			senderPill := a.adwUserPill(cx, adwUserPillOptions{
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
					shown := func() bool { return a.mediaShown(msgAt()) }
					picture := a.trackMedia(cx, func() media.Ref {
						m := msgAt()
						if !isLocationMessage(m) || m.Location.ThumbMXC == "" || !a.mediaShown(m) {
							return media.Ref{}
						}
						loc := m.Location
						return media.Ref{MXC: loc.ThumbMXC, File: loc.ThumbFile, MIME: loc.ThumbMime, Use: media.Inline, Size: inlineImageMaxEdge}
					}, nil)
					return core.View{
						LabelFunc: func() string {
							if !shown() {
								return locales.MediaShowHidden(cx)
							}
							if picture.Failed() {
								return locales.CommonRetry(cx)
							}
							return locales.MsgLocationOpenMapLabel(cx, title())
						},
						OnPress: func(core.PressEvent) {
							if m := msgAt(); !a.mediaShown(m) {
								a.revealMedia(m)
								return
							}
							if picture.Failed() {
								picture.Retry()
								return
							}
							openMap()
						},
						StyleFunc: func() core.Style {
							w, h := uiPt(core.Points(240)), uiPt(core.Points(160))
							if m := msgAt(); isLocationMessage(m) {
								avail := availableWidth()
								if colW := contentWidth.Get(); colW > 0 && (avail == 0 || colW < avail) {
									avail = colW
								}
								w, h = inlineImageBoxSizeScaled(m.Location.ThumbWidth, m.Location.ThumbHeight, false, a.chatImageScaleFactor(), avail)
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
						},
						Children: []core.Node{
							core.Show{
								When: shown,
								Then: func(*core.Scope) core.Node {
									return picture.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: fillBox,
										Loading: func(*core.Scope) core.Node {
											return picture.LoadingRing(uiPt(20), uiPt(2), func() core.Color { return a.roles().TextSubtle })
										},
										Failed: a.mediaFailedIcon(uiPt(22)),
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.MapPin(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(22), Color: a.roles().TextFaint}
												},
											}
										},
									})
								},
								Else: a.hiddenMediaPlaceholder,
							},
						},
					}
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
					p := a.roles()
					return core.Style{
						MaxWidth:      core.Pt(uiPt(360)),
						Direction:     core.Row,
						AlignItems:    core.AlignCenter,
						Gap:           uiPt(10),
						Padding:       edgesXY(uiPt(11), uiPt(9)),
						Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
						CornerRadius:  uiPt(10),
						Background:    p.Card,
						BorderWidth:   1,
						BorderColor:   p.Border,
						Hover:         &core.Style{Background: p.Hover},
						PointerEvents: a.messageContentPointerEvents(),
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
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(uiPt(36)),
										Height:         core.Pt(uiPt(36)),
										CornerRadius:   uiPt(8),
										Background:     a.roles().Hover,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.MapPin(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(17), Color: a.roles().TextSecondary}
										},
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
									if isSelf() {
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
								SVG: lucide.FolderOpen(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
								},
							},
						},
					},
				},
			}
			return core.View{
				Style:    core.Style{AlignSelf: core.AlignStart},
				Children: []core.Node{thumbNode, card},
			}
		},
	}

	// File / audio / video attachment card (zero layout shift with live ProgressRing)
	attachmentNode := core.Show{
		When: func() bool { m := msgAt(); return isAttachmentMessage(m) && !isInlineAudioMessage(m) },
		Then: func(cx *core.Scope) core.Node {
			dlState := func() (downloadItem, bool) {
				m := msgAt()
				if m == nil {
					return downloadItem{}, false
				}
				return a.downloadForMXC(m.MediaMXC)
			}
			isDownloading := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadActive
			}
			isSaved := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadDone && dl.Path != ""
			}
			mainRow := core.View{
				LabelFunc: func() string {
					if isSaved() {
						return locales.DlShowInFolderLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloadingLabel(cx)
					}
					return locales.AttachDownloadLabel(cx)
				},
				Tooltip: a.tooltipFunc(func() string {
					if isSaved() {
						return locales.DlShowInFolderLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloading(cx)
					}
					return locales.AttachDownload(cx)
				}),
				OnPress: func(core.PressEvent) {
					a.downloadOrRevealAttachment(cx, msgAt())
				},
				StyleFunc: func() core.Style {
					return core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        uiPt(10),
						Padding:    edgesXY(uiPt(11), uiPt(9)),
						Hover:      &core.Style{Background: a.roles().Hover},
					}
				},
				Children: []core.Node{
					// Leading file-type icon
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(uiPt(36)),
								Height:         core.Pt(uiPt(36)),
								CornerRadius:   uiPt(8),
								Background:     a.roles().Hover,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVGFunc: func() *core.SVG {
									return attachmentIcon(msgAt())
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(17), Color: a.roles().TextSecondary}
								},
							},
						},
					},
					// Filename + size/MIME metadata
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: uiPt(2)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return attachmentTitle(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   a.chatTextPt(uiPt(13.5)),
										FontWeight: core.FontWeightSemibold,
										Color:      a.roles().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return attachmentMeta(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: a.chatTextPt(uiPt(11.5)),
										Color:    a.roles().TextMuted,
									}
								},
							},
						},
					},
					// Trailing download icon / live circular progress ring / show in folder
					core.View{
						Style: core.Style{
							Width:          core.Pt(uiPt(28)),
							Height:         core.Pt(uiPt(28)),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Show{
								When: isDownloading,
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											dl, _ := dlState()
											return dl.progressPct()
										},
										Indeterminate: func() bool {
											dl, _ := dlState()
											return dl.Total <= 0
										},
										Size:      uiPt(18),
										LineWidth: uiPt(2.2),
										Tint:      func() core.Color { return a.roles().Accent },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: isSaved,
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.FolderOpen(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().Text}
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Download(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
												},
											}
										},
									}
								},
							},
						},
					},
				},
			}
			return core.View{
				TestID: "message-attachment",
				StyleFunc: func() core.Style {
					p := a.roles()
					return core.Style{
						AlignSelf:     core.AlignStart,
						MaxWidth:      core.Pt(uiPt(360)),
						Margin:        core.Edges{Top: uiPt(4), Bottom: uiPt(2)},
						CornerRadius:  uiPt(10),
						Overflow:      core.Hidden,
						Background:    p.Card,
						BorderWidth:   1,
						BorderColor:   p.Border,
						PointerEvents: a.messageContentPointerEvents(),
					}
				},
				Children: []core.Node{
					mainRow,
					core.Show{
						When: func() bool { return isSchemeAttachment(msgAt()) },
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								core.View{StyleFunc: func() core.Style { return core.Style{Height: core.Pt(1), Background: a.roles().Hairline} }},
								a.schemeImportRow(cx, msgAt, a.chatTextScaleFactor, false),
							}
						},
					},
				},
			}
		},
	}

	selectedText := core.NewLinkedSignal(cx, func() string { _ = snapAt().Key; return "" })
	selectionBounds := core.NewLinkedSignal(cx, func() core.Bounds { _ = snapAt().Key; return core.Bounds{} })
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
				cx.AfterFunc(0, func() { selectionJustCleared = false })
			} else if sel.Text != "" {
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
	updateTextSelection := updateTextSelectionFor(bodySelectionRef)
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
	var (
		touchHoldStop  func() bool
		touchHoldAt    core.Point
		touchHoldFired bool
	)
	cancelTouchHold := func() {
		if touchHoldStop != nil {
			touchHoldStop()
			touchHoldStop = nil
		}
	}
	cx.Cleanup(cancelTouchHold)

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

	rowView := core.View{
		Ref:    rowRef,
		TestID: "message-row",
		OnTouch: func(e core.TouchEvent) {
			if len(e.Touches) == 0 || e.Touches[0].Pointer != core.PointerTouch {
				cancelTouchHold()
				touchHolding = false
				return
			}
			at := e.Touches[0].PagePosition
			switch e.Phase {
			case core.TouchStart:
				cancelTouchHold()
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
				touchHoldStop = cx.AfterFunc(holdDelay, func() {
					touchHoldStop = nil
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
					cancelTouchHold()
				}
			default:
				cancelTouchHold()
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
					if slot.inThread {
						cs = a.threadComposer
					}
					a.startReplyToMessage(cs, m)
				}
				return
			}
			textClickArmed = false
			if selectionJustCleared {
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
				if slot.inThread {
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
			snap := snapAt()
			box := rowBoxLayout()
			margin := core.Edges{Left: box.marginL, Right: box.marginR}
			pad := core.Edges{Left: box.padL, Right: box.padR, Bottom: uiPt(messageRowPadBottom)}
			if snap.Compact {
				pad.Top = uiPt(2)
			} else {
				margin.Top, pad.Top = a.messageRowHeadSpacing()
			}
			var corners core.Corners
			if box.radius > 0 {
				if isMsgSelected() {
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
				Background:  bg,
				Hover:       &core.Style{Background: hoverBG},
				Transition: core.Transition{
					Duration:   motionPane,
					Easing:     snappyCurve,
					Properties: core.TransitionBackground,
				},
			}
		},
		Children: []core.Node{
			replyNode,
			core.View{
				OnLayout: func(b core.Bounds) {
					if !isCompact() {
						onHeadBodyLayout(b.Origin.Y)
					}
				},
				StyleFunc: func() core.Style {
					pe := a.messageContentPointerEvents()
					if a.hasSelectedMessages() && isMsgSelected() {
						pe = core.PointerEventsBoxNone
					}
					s := core.Style{
						Direction:     core.Row,
						AlignItems:    core.AlignStart,
						Gap:           uiPt(messageAvatarGap),
						PointerEvents: pe,
					}
					// A headerless emote head row still holds its avatar.
					if !isCompact() && emoteReplacesHeader(msgAt()) {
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
							core.Show{
								When: func() bool {
									m := msgAt()
									return isCompact() && rowHovered.Get() && !a.hasSelectedMessages() && m != nil && !m.Timestamp.IsZero()
								},
								Then: func(tsCx *core.Scope) core.Node {
									return core.View{
										PointerEvents: core.PointerEventsNone,
										StyleFunc: func() core.Style {
											box := rowBoxLayout()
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
							},
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Position: core.Relative, Overflow: core.Hidden},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Gap:      uiPt(2),
									Animated: &core.AnimatedStyle{TranslateX: swipe.TranslateX},
								},
								Children: []core.Node{
									// Header: Sender + Timestamp (only for the first message in a group)
									core.Show{
										When: func() bool { return !isCompact() && !emoteReplacesHeader(msgAt()) },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												StyleFunc: func() core.Style {
													pe := a.messageContentPointerEvents()
													if a.hasSelectedMessages() && isMsgSelected() {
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
															core.Show{
																When: a.hasSelectedMessages,
																Then: func(selCx *core.Scope) core.Node {
																	return core.View{
																		Ref:             senderSelectionRef,
																		Selectable:      true,
																		OnTextSelection: updateTextSelectionFor(senderSelectionRef),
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
																				core.Text{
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
																				},
																			},
																		},
																	)
																},
															},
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
																PointerEvents: a.messageContentPointerEvents(),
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
															sharedKeyBadge(false),
															core.Show{
																When: func() bool { return showSenderTrust(false) },
																Then: func(*core.Scope) core.Node {
																	return senderTrustBadge()
																},
															},
															core.Show{
																When: func() bool {
																	m := msgAt()
																	return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted
																},
																Then: func(*core.Scope) core.Node {
																	return sendingBadge(true)
																},
															},
															core.Show{When: updatingAt, Then: updatingBadge},
															core.Show{
																When: func() bool {
																	m := msgAt()
																	return m != nil && m.IsEdited && !m.IsRedacted
																},
																Then: func(*core.Scope) core.Node {
																	return editedBadge()
																},
															},
															core.Show{
																When: func() bool { vis, _ := translatedBadgeState(false); return vis },
																Then: func(*core.Scope) core.Node {
																	return translatedBadge(false)
																},
															},
														},
													},
												},
											}
										},
									},
									forwardNode,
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
												OnLayout: func(b core.Bounds) {
													if contentWidth.GetUntracked() != b.Size.Width {
														contentWidth.Set(b.Size.Width)
													}
												},
												Style: core.Style{
													Direction: core.Column,
													FlexGrow:  1,
													MinWidth:  core.Pt(0),
													Gap:       uiPt(2),
												},
												Children: []core.Node{
													// Inline image / sticker or file attachment (when applicable)
													a.inlineGallery(msgAt, slot.inThread, availableWidth),
													inlineImageNode,
													attachmentNode,
													core.Show{
														When: func() bool { return isVoiceMessage(msgAt()) },
														Then: func(cx *core.Scope) core.Node { return a.voiceMessageCard(cx, msgAt, transcribeValue) },
													},
													a.messageTranscriptionStatusRow(cx, msgAt, transcribeValue),
													core.Show{
														When: func() bool { return isAudioFileMessage(msgAt()) },
														Then: func(cx *core.Scope) core.Node { return a.audioMessageCard(cx, msgAt) },
													},
													locationNode,
													a.pollCard(msgAt),
													serverNoticeNode,
													a.messageCautionsNode(cx, msgAt),
													core.Show{
														When: func() bool { return showMessageBodyText(msgAt()) },
														Then: func(cx *core.Scope) core.Node {
															return core.Show{
																When: func() bool { return usesRichBody(msgAt()) },
																Then: func(cx *core.Scope) core.Node {
																	var cachedDocReady bool
																	var cachedDocFormatted, cachedDocSpacing bool
																	var cachedDocSrc string
																	var cachedDocEmote string
																	var cachedDocActor emoteActor
																	var cachedDocBG, cachedDocText core.Color
																	var cachedDoc textview.Document
																	return core.View{
																		Ref:   bodySelectionRef,
																		Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			a.richTextView(cx, richTextViewOptions{
																				TestID: "message-body",
																				DocumentFunc: func() textview.Document {
																					m := msgAt()
																					if m == nil {
																						return textview.Document{}
																					}
																					formatted := isFormattedMessage(m)
																					src := PMPMessageBody(m)
																					if formatted {
																						src = PMPMessageFormattedBody(m)
																					}
																					if cur, ok := activeReplacement(); ok {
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
																				},
																				MsgAt:       msgAt,
																				HoveredLink: hoveredLink,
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
																				Highlighter: highlighter,
																				TextScale:   a.chatTextScaleFactor,
																			}),
																		},
																	}
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Show{
																		When: func() bool {
																			m := msgAt()
																			return m != nil && (m.IsIgnored || m.IsRedacted)
																		},
																		Then: func(redCx *core.Scope) core.Node {
																			redactorPill := a.adwUserPill(redCx, adwUserPillOptions{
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
																			senderPill := a.adwUserPill(redCx, adwUserPillOptions{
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
																		Else: func(bodyCx *core.Scope) core.Node {
																			return core.View{
																				Ref:             bodySelectionRef,
																				Selectable:      true,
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
																							if cur, ok := activeReplacement(); ok {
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
																						Selectable: core.SelectableOn,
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
																		},
																	}
																},
															}
														},
													},
												},
											},
											trailingMeta,
										},
									},
									linkPreviewRow,
									a.messageTranslationStatusRow(cx, msgAt, transValue),
									sendErrorBar,
									decryptRetryBar,
									reactionsRow,
									a.threadSummaryRow(cx, threadAt, threadUnreadAt, msgAt),
								},
							},
							swipeLeftFade(),
						},
					},
				},
			},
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
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          uiPt(2),
								Padding:      edgesXY(uiPt(4), uiPt(4)),
								CornerRadius: uiPt(10),
								Background:   p.Popover,
								BorderWidth:  1,
								BorderColor:  p.Border,
								Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(4)}, Blur: uiPt(14), Color: p.Shadow}},
							}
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
								StyleFunc: func() core.Style {
									p := a.roles()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          uiPt(6),
										Padding:      edgesXY(uiPt(10), uiPt(6)),
										CornerRadius: uiPt(7),
										Background:   core.Transparent,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Hover},
										Active:       &core.Style{Background: p.Active},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Copy(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(14), Color: a.roles().Text}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.InputMenuCopy(barCx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13), FontWeight: core.FontWeightMedium, Color: a.roles().Text}
										},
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
			InThread: slot.inThread,
			SelectedText: func() string {
				if sel := menuSelection.Get(); sel != "" {
					return sel
				}
				return selectedText.Get()
			},
			HoveredLink:       menuLink.Get,
			ActiveReplacement: activeReplacement,
			StickerDetails:    getStickerDetails,
			NoLongPress:       true,
			OpenAt:            &openMenuAt,
		},
	)
}
