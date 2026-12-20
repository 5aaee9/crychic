// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
)

const (
	// adwCalendarWidth is seven 32pt day columns.
	adwCalendarWidth core.Points = 224
	// adwCalendarBodyHeight is the weekday row (24pt) and six weeks of
	// 28pt, which the month and year pages fill too, so the calendar never
	// changes size between pages.
	adwCalendarBodyHeight core.Points = 192
)

// adwCalendar is a single-month date picker in the app's palette, after
// GtkCalendar under Libadwaita: the selected day in the accent fill, today
// in bold accent text, days of the neighboring months muted, and flat
// hover/pressed cells. busy, when it returns true, swaps the selected
// day's number for a spinner, so work started by picking a day shows in
// place without resizing anything.
func (a *App) adwCalendar(
	cx *core.Scope,
	value func() base.DateValue,
	disabled func(time.Time) bool,
	busy func() bool,
	busyLabel func() string,
	onChange func(base.DateValue),
	testID string,
) core.Node {
	selectedISO := func() string {
		v := value()
		if !v.IsSet() {
			return ""
		}
		return v.Start.Format("2006-01-02")
	}
	month := func(m int) time.Time { return time.Date(2023, time.Month(max(m, 1)), 1, 0, 0, 0, 0, time.UTC) }

	strong := func() core.Style {
		p := a.roles()
		return core.Style{
			CornerRadius:   uiPt(7),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Cursor:         core.CursorPointer,
			Hover:          &core.Style{Background: p.Hover},
			Active:         &core.Style{Background: p.Active},
			FocusVisible:   &core.Style{BorderColor: p.Focus},
			BorderWidth:    1,
			BorderColor:    core.Transparent,
		}
	}
	selected := func() *core.Style {
		p := a.roles()
		return &core.Style{
			Background: p.Accent,
			Color:      p.OnAccent,
			Hover:      &core.Style{Background: p.Accent},
			Active:     &core.Style{Background: p.Accent},
		}
	}

	cfg := base.CalendarConfig{
		PreviousLabel: baselocales.CalendarPrevious(cx),
		NextLabel:     baselocales.CalendarNext(cx),
		HeaderStyle:   core.Style{Height: core.Pt(uiPt(32)), Margin: core.Edges{Bottom: uiPt(8)}},
		BodyStyle:     core.Style{Height: core.Pt(uiPt(adwCalendarBodyHeight)), Gap: uiPt(16)},
		ItemStyleOf: func(kind base.CalendarItemKind) core.Style {
			p := a.roles()
			switch kind {
			case base.CalendarWeekday:
				return core.Style{MinHeight: core.Pt(uiPt(16)), Margin: core.Edges{Bottom: uiPt(8)}, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Color: p.TextMuted}
			case base.CalendarPrevious, base.CalendarNext:
				return strong().Merge(core.Style{Width: core.Pt(uiPt(28)), Height: core.Pt(uiPt(32)), Color: p.TextSecondary,
					Disabled: &core.Style{Opacity: core.Alpha(0.4), Cursor: core.CursorDefault}})
			case base.CalendarMonthToggle, base.CalendarYearToggle:
				return strong().Merge(core.Style{Height: core.Pt(uiPt(32)), Padding: edgesXY(uiPt(8), 0), Color: p.Text})
			case base.CalendarDay:
				return strong().Merge(core.Style{
					MinHeight: core.Pt(uiPt(28)),
					Color:     p.Text,
					Selected:  selected(),
					Disabled:  &core.Style{Opacity: core.Alpha(0.35), Cursor: core.CursorDefault, Hover: &core.Style{}, Active: &core.Style{}},
					Data:      []core.DataStyle{{Name: "outside", Style: &core.Style{Color: p.TextSubtle}}},
				})
			}
			// Month and year pages.
			return strong().Merge(core.Style{MinHeight: core.Pt(uiPt(36)), Color: p.Text, Selected: selected()})
		},
		RenderItem: func(e base.CalendarEntry) core.Node {
			text := func(s string, size core.Points, weight core.FontWeight) core.Node {
				return core.Text{Content: s, MaxLines: 1, Style: core.Style{FontSize: size, FontWeight: weight}}
			}
			switch e.Kind {
			case base.CalendarPrevious:
				return core.Icon{SVG: lucide.ChevronLeft(), Style: core.Style{FontSize: uiPt(16)}}
			case base.CalendarNext:
				return core.Icon{SVG: lucide.ChevronRight(), Style: core.Style{FontSize: uiPt(16)}}
			case base.CalendarMonthToggle:
				return text(baselocales.CalendarMonthName(cx, month(e.Month)), uiPt(14), core.FontWeightSemibold)
			case base.CalendarYearToggle:
				return text(strconv.Itoa(e.Value), uiPt(14), core.FontWeightSemibold)
			case base.CalendarWeekday:
				// 2023-01-01 is a Sunday.
				return text(baselocales.CalendarWeekday(cx, time.Date(2023, 1, 1+e.Value, 0, 0, 0, 0, time.UTC)), uiPt(12), core.FontWeightMedium)
			case base.CalendarMonth:
				return text(baselocales.CalendarMonthName(cx, month(e.Value)), uiPt(13.5), core.FontWeightMedium)
			case base.CalendarYear:
				return text(strconv.Itoa(e.Value), uiPt(13.5), core.FontWeightMedium)
			}
			date := e.Date
			isSelected := func() bool { return date == selectedISO() }
			return core.Show{
				When: func() bool { return busy != nil && busy() && isSelected() },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID:    testID + "-busy",
						LabelFunc: busyLabel,
						Children: []core.Node{
							nsui.Spinner{Size: uiPt(14), LineWidth: uiPt(1.8), Tint: func() core.Color { return a.roles().OnAccent }},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					today := e.Today
					return core.Text{
						Content:  strconv.Itoa(e.Value),
						MaxLines: 1,
						StyleFunc: func() core.Style {
							st := core.Style{FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium}
							if today {
								// Today reads as bold accent text; once selected it
								// takes the selected fill's foreground instead.
								st.FontWeight = core.FontWeightBold
								if !isSelected() {
									st.Color = a.roles().Accent
								}
							}
							return st
						},
					}
				},
			}
		},
	}
	if disabled != nil {
		cfg.DisabledMatcher = disabled
	}
	return base.Calendar{
		Value:          value,
		OnChange:       onChange,
		TestID:         testID,
		CalendarConfig: cfg,
		Style:          core.Style{Width: core.Pt(uiPt(adwCalendarWidth))},
	}
}
