// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/theme"
)

type reportKind uint8

const (
	reportKindMessage reportKind = iota + 1
	reportKindRoom
	reportKindUser
)

type reportTarget struct {
	Kind    reportKind
	RoomID  id.RoomID
	EventID id.EventID
	UserID  id.UserID
	Sender  id.UserID
	IsSpace bool
}

func (a *App) canReportMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && !m.IsPending && m.EventID != "" && m.Sender != a.selfUserID()
}

func (a *App) openReportMessage(m *state.Message) {
	if a.canReportMessage(m) {
		a.openReportDialog(reportTarget{Kind: reportKindMessage, RoomID: m.RoomID, EventID: m.EventID, Sender: m.Sender})
	}
}

func (a *App) openReportRoom(roomID id.RoomID, isSpace bool) {
	if roomID != "" {
		a.openReportDialog(reportTarget{Kind: reportKindRoom, RoomID: roomID, IsSpace: isSpace})
	}
}

func (a *App) openReportUser(userID id.UserID) {
	if userID != "" && !a.isSelfUser(userID) {
		a.openReportDialog(reportTarget{Kind: reportKindUser, UserID: userID})
	}
}

func reportRoomLabel(cx *core.Scope, isSpace bool) string {
	if isSpace {
		return locales.ReportSpace(cx)
	}
	return locales.ReportRoom(cx)
}

func (a *App) openReportDialog(initial reportTarget) {
	presentActionPopup(a, "report", initial, func(ctl *actionPopupCtl[reportTarget]) actionPopupSpec {
		cx := ctl.Cx
		reason := core.NewSignal(cx, "")
		targetUser := func() id.UserID {
			t := ctl.Target()
			if t.Kind == reportKindMessage {
				return t.Sender
			}
			return t.UserID
		}
		targetRoom := func() id.RoomID {
			if t := ctl.Target(); t.RoomID != "" {
				return t.RoomID
			}
			return a.selectedRoom.Get()
		}
		userPill := a.adwUserPill(cx, adwUserPillOptions{UserID: targetUser, RoomID: targetRoom, TestID: "report-user-pill"})
		roomPill := a.adwRoomPill(cx, adwRoomPillOptions{Target: func() string { return string(targetRoom()) }, TestID: "report-room-pill"})

		return actionPopupSpec{
			Title: func() string {
				t := ctl.Target()
				switch t.Kind {
				case reportKindRoom:
					return reportRoomLabel(cx, t.IsSpace)
				case reportKindUser:
					return locales.ReportUser(cx)
				default:
					return locales.ReportMessage(cx)
				}
			},
			Padding:        core.Edges{Left: uiPt(20), Right: uiPt(20), Top: uiPt(16), Bottom: uiPt(8)},
			Gap:            uiPt(12),
			AllowCloseBusy: true,
			Body: []core.Node{
				core.Text{
					SpansFunc: func() []core.Span {
						t, msgs := ctl.Target(), locales.For(cx)
						room := pillSlot{Token: pillTokenA, Text: string(t.RoomID), Pill: roomPill}
						user := pillSlot{Token: pillTokenA, Text: string(targetUser()), Pill: userPill}
						switch t.Kind {
						case reportKindRoom:
							if t.IsSpace {
								return spliceTemplateSpans(msgs.ReportSpaceDesc(pillTokenA), room)
							}
							return spliceTemplateSpans(msgs.ReportRoomDesc(pillTokenA), room)
						case reportKindUser:
							return spliceTemplateSpans(msgs.ReportUserDesc(pillTokenA), user)
						default:
							return spliceTemplateSpans(msgs.ReportMessageDesc(pillTokenA), user)
						}
					},
					Style: core.Style{FontSize: uiPt(13.5), LineHeight: uiPt(20), Color: theme.ColorTextSecondary},
				},
				a.adwBoxedList(cx,
					a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, nil, reason, false, ctl.Submit),
				),
			},
			ConfirmLabel: func() string { return locales.ReportButton(cx) },
			ConfirmStyle: adwButtonDestructive,
			Prepare: func() (func(context.Context) error, func()) {
				t, svc := ctl.Target(), a.matrix
				if svc == nil {
					return nil, nil
				}
				r := reason.Get()
				return func(ctx context.Context) error {
					switch t.Kind {
					case reportKindMessage:
						return svc.ReportEvent(ctx, t.RoomID, t.EventID, r)
					case reportKindRoom:
						return svc.ReportRoom(ctx, t.RoomID, r)
					default:
						return svc.ReportUser(ctx, t.UserID, r)
					}
				}, func() { a.showToast(locales.ReportSent(cx)) }
			},
		}
	})
}
