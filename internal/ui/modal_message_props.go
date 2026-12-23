// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/msc"
	"crychic/internal/state"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func fallbackStatusEventType(kind state.StatusKind) string {
	switch kind {
	case state.StatusCallVoiceInvite, state.StatusCallVideoInvite:
		return "m.call.invite"
	case state.StatusCallStarted:
		return msc.RTCInvite.Unstable
	case state.StatusCallAnswered:
		return "m.call.answer"
	case state.StatusVerificationRequest:
		return event.EventMessage.Type
	case state.StatusCallRejected:
		return "m.call.reject"
	case state.StatusCallEnded,
		state.StatusCallMissed,
		state.StatusCallConnectionFailed,
		state.StatusCallBusy,
		state.StatusCallFailed:
		return "m.call.hangup"
	default:
		return ""
	}
}

func (a *App) openMessageProperties(m *state.Message) {
	if m == nil || m.IsIgnored {
		return
	}
	var src *matrix.MessageSource
	if a.matrix != nil && m.EventID != "" && m.RoomID != "" {
		src = a.matrix.GetMessageSource(context.Background(), m.RoomID, m.EventID)
	}
	if src == nil {
		evtType := "m.room.message"
		var content map[string]any
		if m.IsRedacted {
			content = map[string]any{}
		} else {
			content = map[string]any{
				"msgtype": m.MsgType,
				"body":    m.Body,
			}
			if m.IsStatus {
				evtType = fallbackStatusEventType(m.StatusKind)
				content = map[string]any{}
			} else if m.UnsupportedType != "" {
				if m.MsgType != "" {
					content = map[string]any{"msgtype": m.MsgType}
				} else {
					evtType = m.UnsupportedType
					content = map[string]any{}
				}
			} else if m.FormattedBody != "" {
				content["formatted_body"] = m.FormattedBody
			}
		}
		fallback := map[string]any{
			"event_id": m.EventID,
			"room_id":  m.RoomID,
			"sender":   m.Sender,
			"type":     evtType,
			"content":  content,
		}
		b, _ := json.Marshal(fallback, jsontext.WithIndent("  "), json.Deterministic(true))
		src = &matrix.MessageSource{
			EventID:      m.EventID,
			RoomID:       m.RoomID,
			Sender:       m.Sender,
			SenderName:   m.SenderName,
			EventType:    evtType,
			Timestamp:    m.Timestamp,
			OriginalJSON: string(b),
			MatrixToLink: a.matrix.MessageLink(m.RoomID, m.EventID, m.Sender),
		}
	}
	src.KeySharedBy = m.KeySharedBy
	a.msgPropsData.Set(src)
}

func (a *App) messagePropertiesDialog(cx *core.Scope) core.Node {
	sourceTab := core.NewSignal(cx, "decrypted") // "decrypted" or "original"

	closeDialog := func() {
		sourceTab.Set("decrypted")
		a.msgPropsData.Set(nil)
	}

	activeJSON := func() string {
		src := a.msgPropsData.Get()
		if src == nil {
			return ""
		}
		if src.DecryptedJSON != "" && sourceTab.Get() == "decrypted" {
			return src.DecryptedJSON
		}
		return src.OriginalJSON
	}

	tabBtn := func(tabID string, label func() string) core.Node {
		return core.View{
			LabelFunc: label,
			Role:      core.RoleTab,
			OnPress: func(core.PressEvent) {
				sourceTab.Set(tabID)
			},
			StyleFunc: func() core.Style {
				p := a.roles()
				bg := core.Transparent
				if sourceTab.Get() == tabID {
					bg = p.Active
				}
				return core.Style{
					Padding:      edgesXY(uiPt(10), uiPt(4)),
					CornerRadius: uiPt(6),
					Background:   bg,
					Cursor:       core.CursorPointer,
					Hover:        &core.Style{Background: p.Hover},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						p := a.roles()
						c := p.TextSecondary
						w := core.FontWeightMedium
						if sourceTab.Get() == tabID {
							c = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{FontSize: uiPt(12), FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.msgPropsData.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc:        func() string { return locales.ModalMsgPropsTitle(cx) },
		Width:            uiPt(580),
		Height:           uiPt(560),
		MobileFullScreen: true,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction: core.Column,
							Padding:   core.Edges{Left: uiPt(16), Top: uiPt(14), Right: uiPt(16), Bottom: uiPt(16)},
							Gap:       uiPt(14),
						},
						Children: []core.Node{
							a.adwPreferencesGroupFunc(cx, func() string { return locales.DetailsTitle(cx) }, nil,
								a.adwActionRowFunc(cx, func() string { return locales.ModalEventID(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										return string(s.EventID)
									}
									return ""
								}, core.Icon{
									SVG:       lucide.Copy(),
									StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted} },
								}, func() {
									if s := a.msgPropsData.Get(); s != nil && s.EventID != "" {
										cx.SetClipboard(string(s.EventID))
										a.showToast(locales.ModalCopiedEventID(cx))
									}
								}),
								a.adwActionRowFunc(cx, func() string { return locales.DetailsRoomID(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										return string(s.RoomID)
									}
									return ""
								}, core.Icon{
									SVG:       lucide.Copy(),
									StyleFunc: func() core.Style { return core.Style{FontSize: uiPt(14), Color: a.roles().TextMuted} },
								}, func() {
									if s := a.msgPropsData.Get(); s != nil && s.RoomID != "" {
										cx.SetClipboard(string(s.RoomID))
										a.showToast(locales.RoomCopiedID(cx))
									}
								}),
								a.adwActionRowFunc(cx, func() string { return locales.ModalSender(cx) }, nil, core.Show{
									When: func() bool {
										s := a.msgPropsData.Get()
										return s != nil && s.Sender != ""
									},
									Then: func(cx *core.Scope) core.Node {
										return a.adwUserPill(cx, adwUserPillOptions{
											UserID: func() id.UserID {
												if s := a.msgPropsData.Get(); s != nil {
													return s.Sender
												}
												return ""
											},
											RoomID: func() id.RoomID {
												if s := a.msgPropsData.Get(); s != nil {
													return s.RoomID
												}
												return a.selectedRoom.Get()
											},
											FallbackName: func() string {
												if s := a.msgPropsData.Get(); s != nil {
													return s.SenderName
												}
												return ""
											},
											LabelFormat: func(name string) string { return locales.ModalSenderLabel(cx, name) },
											TestID:      "msg-props-sender-pill",
										})
									},
								}, nil),
								a.adwActionRowFunc(cx, func() string { return locales.ModalTimestamp(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil && !s.Timestamp.IsZero() {
										return locales.DateTimeSeconds(cx, s.Timestamp.Local())
									}
									return ""
								}, nil, nil),
								a.adwActionRowFunc(cx, func() string { return locales.ModalType(cx) }, func() string {
									if s := a.msgPropsData.Get(); s != nil {
										if s.Encrypted {
											return locales.ModalTypeEncrypted(cx, s.EventType)
										}
										return s.EventType
									}
									return ""
								}, nil, nil),
							),
							core.Show{
								When: func() bool {
									s := a.msgPropsData.Get()
									return s != nil && s.PrevSender != ""
								},
								Then: func(cx *core.Scope) core.Node {
									pill := a.adwUserPill(cx, adwUserPillOptions{
										UserID: func() id.UserID {
											if s := a.msgPropsData.Get(); s != nil {
												return s.PrevSender
											}
											return ""
										},
										RoomID: func() id.RoomID {
											if s := a.msgPropsData.Get(); s != nil {
												return s.RoomID
											}
											return ""
										},
										FallbackName: func() string {
											if s := a.msgPropsData.Get(); s != nil {
												return s.PrevSenderName
											}
											return ""
										},
										TestID: "msg-props-prev-sender-pill",
									})
									return core.Text{
										SpansFunc: func() []core.Span {
											s := a.msgPropsData.Get()
											if s == nil || s.PrevSender == "" {
												return nil
											}
											msgs := locales.For(cx)
											return userWithIDSpans(msgs, msgs.ModalPreviousSender, s.PrevSender, s.PrevSenderName, pill)
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
										},
									}
								},
							},
							core.Show{
								When: func() bool {
									s := a.msgPropsData.Get()
									return s != nil && s.KeySharedBy != ""
								},
								Then: func(cx *core.Scope) core.Node {
									user := func() id.UserID {
										if s := a.msgPropsData.Get(); s != nil {
											return s.KeySharedBy
										}
										return ""
									}
									pill := a.adwUserPill(cx, adwUserPillOptions{
										UserID: user,
										RoomID: func() id.RoomID {
											if s := a.msgPropsData.Get(); s != nil {
												return s.RoomID
											}
											return ""
										},
										TestID: "msg-props-key-sharer-pill",
									})
									return core.Text{
										SpansFunc: func() []core.Span {
											msgs := locales.For(cx)
											return userWithIDSpans(msgs, msgs.MsgKeysSharedBy, user(), "", pill)
										},
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: a.roles().TextSecondary}
										},
									}
								},
							},
							// Event Source JSON section
							core.View{
								Style: core.Style{Direction: core.Column, Gap: uiPt(8)},
								Children: []core.Node{
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Gap:            uiPt(8),
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.ModalEventSource(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   uiPt(13),
														FontWeight: core.FontWeightBold,
														Color:      a.roles().Text,
													}
												},
											},
											core.Show{
												When: func() bool {
													s := a.msgPropsData.Get()
													return s != nil && s.DecryptedJSON != ""
												},
												Then: func(*core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(4)},
														Children: []core.Node{
															tabBtn("decrypted", func() string { return locales.ModalTabDecrypted(cx) }),
															tabBtn("original", func() string { return locales.ModalTabOriginal(cx) }),
														},
													}
												},
											},
										},
									},
									a.jsonSourceBlock(activeJSON),
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			core.Show{
				When: func() bool {
					s := a.msgPropsData.Get()
					return s != nil && s.MatrixToLink != ""
				},
				Then: func(*core.Scope) core.Node {
					return a.adwCompactButton(cx, func() string { return locales.MsgCopyLink(cx) }, adwButtonRegular, func() {
						if s := a.msgPropsData.Get(); s != nil && s.MatrixToLink != "" {
							cx.SetClipboard(s.MatrixToLink)
							a.showToast(locales.MsgCopiedMessageLink(cx))
						}
					})
				},
			},
			a.adwCompactButton(cx, func() string { return locales.ModalCopySource(cx) }, adwButtonRegular, func() {
				if j := activeJSON(); j != "" {
					cx.SetClipboard(j)
					a.showToast(locales.ModalCopiedSource(cx))
				}
			}),
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closeDialog),
		},
	})
}
