// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func (a *App) jumpToDate(ctx context.Context, svc *matrix.Service, roomID id.RoomID, day time.Time) (id.EventID, error) {
	if a.jumpToDateFn != nil {
		return a.jumpToDateFn(ctx, roomID, day)
	}
	if svc == nil {
		return "", nil
	}
	return svc.JumpToDate(ctx, roomID, day)
}

// jumpDatePicker is a jump-to-date popover's state. Picking a day loads the
// timeline there and closes the popover. While it loads, the picked day shows
// a spinner in place; a failure shows as a toast and leaves the popover open
// so another day can be picked.
type jumpDatePicker struct {
	a       *App
	cx      *core.Scope
	open    *core.Signal[bool]
	picked  *core.Signal[base.DateValue]
	loading *core.Signal[bool]
	cancel  context.CancelFunc
	seq     uint64
	// onClose hears the popover close, jumped after a successful jump.
	onClose func(jumped bool)
}

func (a *App) newJumpDatePicker(cx *core.Scope, onClose func(jumped bool)) *jumpDatePicker {
	j := &jumpDatePicker{
		a:       a,
		cx:      cx,
		open:    core.NewSignal(cx, false),
		picked:  core.NewSignal(cx, base.DateValue{}),
		loading: core.NewSignal(cx, false),
		onClose: onClose,
	}
	cx.Cleanup(func() {
		j.seq++
		if j.cancel != nil {
			j.cancel()
		}
	})
	return j
}

func (j *jumpDatePicker) stop() {
	j.seq++
	if j.cancel != nil {
		j.cancel()
		j.cancel = nil
	}
	j.loading.Set(false)
}

// SetOpen opens the popover with initial selected, or closes it.
func (j *jumpDatePicker) SetOpen(v bool, initial base.DateValue) {
	j.stop()
	if v {
		j.picked.Set(initial)
	}
	wasOpen := j.open.GetUntracked()
	j.open.Set(v)
	if wasOpen && !v && j.onClose != nil {
		j.onClose(false)
	}
}

func (j *jumpDatePicker) jump(v base.DateValue) {
	a, cx := j.a, j.cx
	roomID := a.selectedRoom.Get()
	if !v.IsSet() || roomID == "" {
		return
	}
	j.stop()
	j.picked.Set(v)
	j.loading.Set(true)
	y, m, d := v.Start.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, cx.WallTime().Location())
	ctx, c := context.WithCancel(context.Background())
	j.cancel = c
	j.seq++
	mine := j.seq
	svc := a.matrix
	go func() {
		resolved, err := a.jumpToDate(ctx, svc, roomID, day)
		cx.Post(func() {
			if mine != j.seq {
				return
			}
			j.cancel = nil
			c()
			j.loading.Set(false)
			if svc != a.matrix {
				return
			}
			if err != nil {
				a.showErrorToast(err, formatMatrixError(locales.For(cx), err))
				return
			}
			if a.selectedRoom.Get() != roomID {
				return
			}
			j.open.Set(false)
			if j.onClose != nil {
				j.onClose(true)
			}
			if resolved != "" {
				a.chatView.JumpToMessageWithSource(roomID, resolved, "", jumpSourceDate)
			}
		})
	}()
}

func (j *jumpDatePicker) popupStyle() core.Style {
	p := j.a.roles()
	return core.Style{
		Padding:      core.All(uiPt(12)),
		Gap:          uiPt(8),
		CornerRadius: uiPt(10),
		Background:   p.Popover,
		BorderWidth:  1,
		BorderColor:  p.Border,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: uiPt(6)}, Blur: uiPt(18), Color: p.Shadow}},
		Transition: core.Transition{
			Duration:   140 * time.Millisecond,
			Easing:     snappyCurve,
			Properties: core.TransitionOpacity | core.TransitionTransform,
		},
	}
}

// content is the popover's calendar; testID prefixes its test IDs.
func (j *jumpDatePicker) content(testID string) core.Node {
	return core.Show{
		When: j.open.Get,
		Then: func(popCx *core.Scope) core.Node {
			return j.a.adwCalendar(
				popCx,
				j.picked.Get,
				func(day time.Time) bool { return isFutureDay(day, popCx.WallTime()) },
				j.loading.Get,
				func() string { return locales.ChatJumpingToDate(popCx) },
				j.jump,
				testID+"-calendar",
			)
		},
	}
}

var (
	jumpDateStartingStyle = core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: -6}}
	jumpDateEndingStyle   = core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}}
)

// jumpDateButton is the room header's jump-to-date button.
func (a *App) jumpDateButton(cx *core.Scope, j *jumpDatePicker) core.Node {
	p := a.jumpDatePopover(cx, j)
	p.Tooltip = a.tooltipFunc(p.LabelFunc)
	p.StyleFunc = func() core.Style {
		pal := a.roles()
		bg := core.Transparent
		if j.open.Get() {
			bg = pal.Active
		}
		return core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			CornerRadius:   uiPt(7),
			Background:     bg,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Hover:          &core.Style{Background: pal.Hover},
		}
	}
	p.Trigger = core.Icon{
		SVG: lucide.Calendar(),
		StyleFunc: func() core.Style {
			pal := a.roles()
			c := pal.TextSecondary
			if j.open.Get() {
				c = pal.Text
			}
			return core.Style{FontSize: uiPt(16), Color: c}
		},
	}
	return p
}

// jumpDateAnchor overlays its parent with a press-through anchor that shows
// j's popover when j opens elsewhere, such as from a menu.
func (a *App) jumpDateAnchor(cx *core.Scope, j *jumpDatePicker) core.Node {
	p := a.jumpDatePopover(cx, j)
	p.Disabled = func() bool { return true }
	p.Trigger = core.Group{}
	p.Style = core.Style{Position: core.Absolute, Left: core.Pt(0), Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), PointerEvents: core.PointerEventsNone}
	return p
}

// jumpDatePopover is j's popover, its trigger left to the caller.
func (a *App) jumpDatePopover(cx *core.Scope, j *jumpDatePicker) base.Popover {
	return base.Popover{
		Open:           j.open.Get,
		OnOpenChange:   func(v bool, _ base.Reason) { j.SetOpen(v, base.DateValue{}) },
		Placement:      core.PlaceBottom,
		Align:          core.AlignEnd,
		Offset:         uiPt(4),
		Margin:         uiPt(8),
		LabelFunc:      func() string { return locales.ChatJumpToDate(cx) },
		TestID:         "chat-jump-date",
		StartingStyle:  jumpDateStartingStyle,
		EndingStyle:    jumpDateEndingStyle,
		PopupStyleFunc: j.popupStyle,
		Children:       []core.Node{j.content("chat-jump-date")},
	}
}

// isFutureDay reports whether a calendar day, a UTC date, falls after the
// local date of now.
func isFutureDay(day, now time.Time) bool {
	y, m, d := now.Date()
	return day.After(time.Date(y, m, d, 0, 0, 0, 0, time.UTC))
}
