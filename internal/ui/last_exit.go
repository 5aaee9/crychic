// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/applog"
	"crychic/internal/locales"
)

// SetExitReport offers r in a toast that stays until the user saves or
// closes it. Call it before the root view mounts.
func (a *App) SetExitReport(r applog.ExitReport) {
	a.exitReportAtStart = &r
	a.startupCrashes = append([]applog.Crash(nil), r.Crashes...)
}

// saveExitReport zips the report off the engine goroutine, then asks where
// to save it; cx is the root scope, which outlives the toast.
func (a *App) saveExitReport(cx *core.Scope) {
	report := a.exitReport.Get()
	if report == nil || a.exitReportSaving {
		return
	}
	a.exitReportSaving = true
	exported := *report
	exported.Redact = a.redactReports()
	go func() {
		var buf bytes.Buffer
		err := exported.WriteZip(&buf)
		cx.Post(func() {
			if err != nil {
				a.exitReportSaving = false
				a.showToast(locales.LastExitSaveFailed(cx, err.Error()))
				return
			}
			name := "crychic-report-" + time.Now().Format("20060102-150405") + ".zip"
			cx.SaveFile(core.SaveOptions{Name: name, Data: buf.Bytes()}, func(saved bool, path string, err error) {
				a.exitReportSaving = false
				switch {
				case err != nil:
					a.showToast(locales.LastExitSaveFailed(cx, err.Error()))
				case saved:
					a.exitReport.Set(nil)
					a.showToast(locales.DlSavedToast(cx, savedToastName(path, name)))
				}
			})
		})
	}()
}

// exitReportToast is the toast's content for the exit report: its message,
// a button that saves the report and a close button.
func (a *App) exitReportToast(root *core.Scope) []core.Node {
	return []core.Node{
		core.Text{
			ContentFunc: func() string { return locales.LastExitToast(root) },
			StyleFunc: func() core.Style {
				p := a.roles()
				return core.Style{FlexShrink: core.Shrink(1), Color: p.Text, FontSize: uiPt(13), FontWeight: core.FontWeightMedium}
			},
		},
		a.adwCompactButton(root, func() string { return locales.LastExitSave(root) }, adwButtonRegular, func() {
			a.saveExitReport(root)
		}),
		a.adwIconButtonFunc(root, lucide.X, func() string { return locales.CommonClose(root) }, nil, func() {
			a.exitReport.Set(nil)
		}),
	}
}
