// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/matrix/delayed"
	"crychic/internal/matrix/mxerr"
	"crychic/internal/state"
)

// sendLaterRequest is a draft the send-later dialog is scheduling: the
// composer it came from and the room it goes to.
type sendLaterRequest struct {
	cs   *composerState
	room id.RoomID
}

func (a *App) scheduleText(ctx context.Context, svc *matrix.Service, roomID id.RoomID, text string, rel matrix.Relation, previews []*event.BeeperLinkPreview, at time.Time) error {
	if a.scheduleTextFn != nil {
		return a.scheduleTextFn(ctx, roomID, text, rel, previews, at)
	}
	if svc == nil {
		return mxerr.ErrClientUnavailable
	}
	return svc.ScheduleText(ctx, roomID, text, rel, true, previews, at)
}

// canSendLater reports whether cs's draft can be sent later: the homeserver
// supports it, and the draft is text alone, not an edit, an upload or a
// slash command, which only make sense now.
func (a *App) canSendLater(cs *composerState) bool {
	_ = a.rev.Get()
	rid := a.selectedRoom.Get()
	if rid == "" || cs.editing.Get() != nil || !a.serverCapabilities().DelayedEvents.Available() {
		return false
	}
	text := strings.TrimSpace(cs.text.Get())
	if text == "" {
		return false
	}
	if !strings.HasPrefix(text, "//") {
		if _, _, isCmd := matrix.ParseSlashCommand(text); isCmd {
			return false
		}
	}
	total, _, _ := a.roomUploadReadiness(composerTarget{Room: rid, Thread: cs.threadRoot()})
	return total == 0
}

// openSendLater opens the send-later dialog for cs's draft.
func (a *App) openSendLater(cs *composerState) {
	if !a.canSendLater(cs) {
		return
	}
	a.sendLaterTarget.Set(&sendLaterRequest{cs: cs, room: a.selectedRoom.Get()})
}

// sendButtonMenu wraps the send button so its context menu, from a right
// click or a long press, offers sending as plain text or sending later.
func (a *App) sendButtonMenu(cx *core.Scope, cs *composerState, canSend func() bool, sendCurrent func(formatted bool), button core.Node) core.Node {
	canPlain := func() bool {
		return canSend() && strings.TrimSpace(cs.text.Get()) != ""
	}
	open := core.NewSignal(cx, false)
	menu := a.adwContextMenu(
		core.Style{FlexShrink: core.NoShrink},
		func(want bool, _ base.Reason) {
			if want && !canPlain() && !a.canSendLater(cs) {
				return
			}
			open.Set(want)
		},
		button,
		core.Show{
			When: canPlain,
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Type, func() string { return locales.ChatEmoteChoiceSendPlain(cx) }, func() {
					sendCurrent(false)
				})
			},
		},
		core.Show{
			When: func() bool { return a.canSendLater(cs) },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Clock, func() string { return locales.ChatSendLater(cx) }, func() {
					a.openSendLater(cs)
				})
			},
		},
	)
	menu.Open = open.Get
	return menu
}

// sendLaterDefault is the time the dialog offers first: an hour from this
// minute, rounded up to five minutes, or as late as the homeserver allows if
// sooner.
func sendLaterDefault(now time.Time, maxDelay time.Duration) time.Time {
	at := now.Truncate(time.Minute).Add(time.Hour + 4*time.Minute).Truncate(5 * time.Minute)
	if maxDelay > 0 && at.Sub(now) > maxDelay {
		at = now.Add(maxDelay).Truncate(time.Minute)
	}
	return at
}

// sendLaterAt is the moment day and t name in loc.
func sendLaterAt(day base.DateValue, t base.TimeOfDay, loc *time.Location) time.Time {
	if !day.IsSet() {
		return time.Time{}
	}
	y, m, d := day.Start.Date()
	return time.Date(y, m, d, t.Hour, t.Minute, 0, 0, loc)
}

// checkSendLater reports why at cannot be picked to send at, or nil.
func checkSendLater(at, now time.Time, support delayed.Support) error {
	if at.IsZero() || !at.After(now) {
		return matrix.ErrScheduleTimePassed
	}
	if !support.AllowsDelay(at.Sub(now)) {
		return delayed.ErrDelayTooLarge
	}
	return nil
}

// sendLaterDayDisabled reports whether no time on a calendar day, a UTC
// date, can be picked: the day has passed, or is past the homeserver's
// maximum delay.
func sendLaterDayDisabled(day, now time.Time, maxDelay time.Duration) bool {
	y, m, d := now.Date()
	if day.Before(time.Date(y, m, d, 0, 0, 0, 0, time.UTC)) {
		return true
	}
	if maxDelay <= 0 {
		return false
	}
	ly, lm, ld := now.Add(maxDelay).Date()
	return day.After(time.Date(ly, lm, ld, 0, 0, 0, 0, time.UTC))
}

func (a *App) sendLaterDialog(cx *core.Scope) core.Node {
	day := core.NewSignal(cx, base.DateValue{})
	timeOfDay := core.NewSignal(cx, base.TimeOfDay{})
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	support := func() delayed.Support {
		_ = a.rev.Get()
		return a.serverCapabilities().DelayedEvents
	}
	picked := func() time.Time {
		return sendLaterAt(day.Get(), timeOfDay.Get(), cx.WallTime().Location())
	}
	encrypted := func() bool {
		_ = a.rev.Get()
		req := a.sendLaterTarget.Get()
		if req == nil || a.store == nil {
			return false
		}
		var enc bool
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[req.room]; r != nil {
				enc = r.IsEncrypted
			}
		})
		return enc
	}
	// Each opening starts from the default time.
	cx.Effect(func() {
		if a.sendLaterTarget.Get() == nil {
			return
		}
		cx.Untrack(func() {
			now := cx.WallTime()
			at := sendLaterDefault(now, support().MaxDelay)
			day.Set(base.DateValue{Start: base.NewDate(at.Year(), at.Month(), at.Day(), base.TimeOfDay{})})
			timeOfDay.Set(base.TimeOfDay{Hour: at.Hour(), Minute: at.Minute()})
			busy.Set(false)
			errText.Set("")
		})
	})

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.sendLaterTarget.Set(nil)
	}

	confirm := func() {
		req := a.sendLaterTarget.Get()
		if busy.Get() || req == nil {
			return
		}
		at := picked()
		if err := checkSendLater(at, cx.WallTime(), support()); err != nil {
			errText.Set(a.inlineMatrixError(locales.For(cx), err))
			return
		}
		cs := req.cs
		text := strings.TrimSpace(cs.text.Get())
		if text == "" {
			a.sendLaterTarget.Set(nil)
			return
		}
		reply := cs.replyTo.Get()
		rel := cs.relation(reply)
		previews := cs.linkPreviews(text)
		busy.Set(true)
		errText.Set("")
		svc := a.matrix
		go func() {
			err := a.scheduleText(context.Background(), svc, req.room, text, rel, previews, at)
			cx.Post(func() {
				busy.Set(false)
				if svc != a.matrix {
					return
				}
				if err != nil {
					errText.Set(locales.ChatScheduleFailed(cx, a.inlineMatrixError(locales.For(cx), err)))
					return
				}
				a.sendLaterTarget.Set(nil)
				// The draft went out; anything typed meanwhile stays.
				if a.selectedRoom.Get() == req.room && strings.TrimSpace(cs.text.Get()) == text {
					cs.clearDraftTranslation()
					cs.text.Set("")
					cs.dismissedPreview.Set("")
					if cs.replyTo.Get() == reply {
						cs.replyTo.Set(nil)
					}
				}
				recordSentTextEmoji(svc, req.room, text, true)
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.sendLaterTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.SendLaterTitle(cx) },
		Width:     uiPt(320),
		Body: []core.Node{
			core.View{
				TestID: "send-later",
				Style:  core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12), AlignItems: core.AlignCenter},
				Children: []core.Node{
					core.Show{
						When: func() bool { return a.sendLaterTarget.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return a.adwCalendar(
								cx,
								day.Get,
								func(d time.Time) bool { return sendLaterDayDisabled(d, cx.WallTime(), support().MaxDelay) },
								func() bool { return false },
								func() string { return "" },
								func(v base.DateValue) {
									day.Set(v)
									errText.Set("")
								},
								"send-later-calendar",
							)
						},
					},
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Width:          core.Pt(uiPt(adwCalendarWidth)),
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.SendLaterTime(cx) },
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13.5), Color: a.roles().Text}
								},
							},
							nsui.TimeField{
								Value:     timeOfDay.Get,
								Precision: base.TimeMinute,
								OnChange: func(v base.TimeOfDay) {
									timeOfDay.Set(v)
									errText.Set("")
								},
								Label:  locales.SendLaterTime(cx),
								TestID: "send-later-time",
							},
						},
					},
					// The line under the pickers says when the message goes,
					// or why that time cannot be picked; it keeps its height
					// so the dialog never resizes.
					core.Text{
						TestID: "send-later-summary",
						ContentFunc: func() string {
							if e := errText.Get(); e != "" {
								return e
							}
							at := picked()
							if err := checkSendLater(at, cx.WallTime(), support()); err != nil {
								return formatMatrixError(locales.For(cx), err)
							}
							return locales.SendLaterSummary(cx, at)
						},
						MaxLines: 2,
						StyleFunc: func() core.Style {
							p := a.roles()
							c := p.TextMuted
							if errText.Get() != "" || checkSendLater(picked(), cx.WallTime(), support()) != nil {
								c = p.Danger
							}
							return core.Style{
								Width:     core.Pt(uiPt(adwCalendarWidth)),
								MinHeight: core.Pt(uiPt(36)),
								FontSize:  uiPt(12.5),
								Color:     c,
							}
						},
					},
					core.Show{
						When: encrypted,
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.SendLaterEncryptedNote(cx) },
								StyleFunc: func() core.Style {
									return core.Style{
										Width:    core.Pt(uiPt(adwCalendarWidth)),
										FontSize: uiPt(12.5),
										Color:    a.roles().TextMuted,
									}
								},
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string { return locales.SendLaterSchedule(cx) }, adwButtonSuggested, confirm),
		},
	})
}
