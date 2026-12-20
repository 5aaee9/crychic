// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"database/sql"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/locales"
	"crychic/internal/profiling"
	"crychic/internal/uiprof"
)

// exportDiagnostics collects app metadata, startup crash traces, recent log
// segments, the last finished profile recording, and UI trace recordings
// into a zip archive off the engine goroutine, then prompts where to save
// it. cx must outlive the settings page (the root scope). done, if not nil,
// runs once the save prompt closes, saved or not, with false when the
// archive could not be built or an export is already running.
func (a *App) exportDiagnostics(cx *core.Scope, done func(ok bool)) {
	finish := func(ok bool) {
		if done != nil {
			done(ok)
		}
	}
	if a.diagnosticsExporting == nil || a.diagnosticsExporting.Get() {
		finish(false)
		return
	}
	a.diagnosticsExporting.Set(true)

	logsDir := a.dirs.Logs
	cacheDir := a.dirs.Cache
	langPref := ""
	if a.language != nil {
		langPref = a.language.Get()
	}
	locale := cx.Env().Locale()
	crashes := append([]applog.Crash(nil), a.startupCrashes...)
	capturedEnv := a.collectEnvironment(cx)
	redact := a.redactReports()
	var pools map[string]sql.DBStats
	if a.accounts != nil {
		pools = a.accounts.DatabasePoolStats()
	}

	go func() {
		logs, err := applog.Segments(logsDir)
		var profiles, traces []string
		if err == nil && cacheDir != "" {
			profiles, err = profiling.LatestFiles(profiling.Dir(cacheDir))
		}
		if err == nil && cacheDir != "" {
			traces, err = uiprof.TraceFiles(cacheDir)
		}
		var buf bytes.Buffer
		if err == nil {
			diag := applog.Diagnostics{
				Info: applog.DiagnosticsInfo{
					Version:     crychic.Version,
					Platform:    runtime.GOOS + "/" + runtime.GOARCH,
					Language:    langPref,
					Locale:      locale,
					ExportedAt:  time.Now().UTC().Format(time.RFC3339),
					Environment: &capturedEnv,
				},
				Crashes:  crashes,
				Logs:     logs,
				Profiles: profiles,
				Traces:   traces,
				Storage:  new(applog.StorageStats(pools)),
				Redact:   redact,
			}
			err = diag.WriteZip(&buf)
		}
		cx.Post(func() {
			if err != nil {
				a.diagnosticsExporting.Set(false)
				a.showToast(locales.SettingsAboutExportFailed(cx, err.Error()))
				finish(false)
				return
			}
			name := "crychic-diagnostics-" + time.Now().Format("20060102-150405") + ".zip"
			cx.SaveFile(core.SaveOptions{Name: name, Data: buf.Bytes()}, func(saved bool, path string, err error) {
				a.diagnosticsExporting.Set(false)
				switch {
				case err != nil:
					a.showToast(locales.SettingsAboutExportFailed(cx, err.Error()))
				case saved:
					a.showToast(locales.DlSavedToast(cx, savedToastName(path, name)))
				}
				finish(true)
			})
		})
	}()
}

// collectEnvironment builds the sanitized environment report from the
// App's current UI signals and the platform environment. Values are read
// on the engine goroutine; the caller keeps the returned report.

func (a *App) collectEnvironment(cx *core.Scope) applog.EnvironmentReport {
	info := core.App()

	var langPref, appearance, scheme, contrast, accent string
	if a.language != nil {
		langPref = a.language.Get()
	}
	if a.appearance != nil {
		appearance = string(a.appearance.Get())
	}
	if a.darkScheme != nil {
		scheme = a.variant(a.isDark()).ID
		contrast = string(a.contrast.Get())
	}
	if a.accentColor != nil {
		accent = string(a.accentColor.Get())
	}

	var displays []applog.DisplaySnapshot
	for _, d := range cx.Env().Displays() {
		displays = append(displays, applog.DisplaySnapshot{
			Width:       int(pointToPx(d.Frame.Size.Width, d.Scale)),
			Height:      int(pointToPx(d.Frame.Size.Height, d.Scale)),
			Scale:       d.Scale,
			RefreshRate: d.RefreshRate,
			Main:        d.Main,
			HDR:         d.HDR,
		})
	}
	win := cx.Env().Window()

	native := core.NativeRuntime()
	images := make([]applog.ImageDecoder, 0, len(native.Images))
	for _, d := range native.Images {
		images = append(images, applog.ImageDecoder{Name: d.Name, MIMETypes: d.MIMETypes, Off: d.Off})
	}

	gpuOK := cx.Env().SupportsGPU()
	dark := cx.Env().Dark()
	return applog.CollectEnvironment(applog.EnvironmentInput{
		AppName:       info.Name,
		AppID:         info.ID,
		AppBuild:      info.Build,
		Development:   info.Development,
		OS:            "",
		OSVersion:     "",
		DeviceModel:   cx.Env().DeviceModel(),
		CPUCores:      cx.Env().HardwareConcurrency(),
		MemoryGiB:     cx.Env().DeviceMemoryGB(),
		DisplayServer: cx.Env().DisplayServer(),
		SupportsGPU:   &gpuOK,
		PixelRatio:    cx.Env().PixelRatio(),
		WindowWidth:   int(pointToPx(win.Width, cx.Env().PixelRatio())),
		WindowHeight:  int(pointToPx(win.Height, cx.Env().PixelRatio())),
		Displays:      displays,
		Fonts: applog.FontSnapshot{
			UI:        native.Fonts.UI,
			SansSerif: native.Fonts.SansSerif,
			Serif:     native.Fonts.Serif,
			Monospace: native.Fonts.Monospace,
		},
		FontLibs: []applog.RuntimeLib{
			{Name: "Fontconfig", Version: native.Fonts.Fontconfig},
			{Name: "HarfBuzz", Version: native.Fonts.HarfBuzz},
		},
		Images:      images,
		Appearance:  appearance,
		ColorScheme: scheme,
		Contrast:    contrast,
		Accent:      accent,
		Dark:        &dark,
		Language:    langPref,
		Locale:      cx.Env().Locale(),
	})
}

func pointToPx(pts core.Points, scale float32) float32 {
	if scale > 0 {
		return float32(pts) * scale
	}
	return float32(pts)
}

// copyEnvironmentInfo writes the sanitized environment report to the clipboard.
func (a *App) copyEnvironmentInfo(cx *core.Scope) {
	report := a.collectEnvironment(cx)
	cx.SetClipboard(report.FormatText())
	a.showToast(locales.SettingsAboutCopiedEnvironment(cx))
}

// diagnosticState is the diagnostic mode lifecycle of this launch.
type diagnosticState int

const (
	diagnosticOff diagnosticState = iota
	diagnosticOn
	// diagnosticLeaving stops the recording and exports diagnostics before
	// restarting in normal mode.
	diagnosticLeaving
)

// SetDiagnosticMode marks this launch as started in diagnostic mode and
// hands over the profile recording started at launch, nil if it could not
// start. Call before Root.
func (a *App) SetDiagnosticMode(rec *profiling.Recorder) {
	a.profileMu.Lock()
	a.diagnosticSince = time.Now()
	a.profileRec = rec
	a.profileMu.Unlock()
}

// StopProfileRecording stops the running recording, if any. main calls it
// on exit; it is safe to call more than once.
func (a *App) StopProfileRecording() error {
	a.profileMu.Lock()
	rec := a.profileRec
	a.profileRec = nil
	a.profileMu.Unlock()
	return rec.Stop()
}

// DiagnosticFlag is the command-line flag, --diagnostic, that starts a
// launch in diagnostic mode, with nsgo's --nsgo-fps for its performance
// monitor. Restarting adds or removes both, so the mode lasts one launch.
const DiagnosticFlag = "diagnostic"

// withDiagnosticFlags returns args, the arguments the app started with,
// with diagnostic mode's flags added when on and removed when not, ahead of
// any "--" that ends the flags.
func withDiagnosticFlags(args []string, on bool) []string {
	end := len(args)
	if i := slices.Index(args, "--"); i >= 0 {
		end = i
	}
	out := make([]string, 0, len(args)+2)
	for _, arg := range args[:end] {
		name, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || (name != DiagnosticFlag && name != "nsgo-fps") {
			out = append(out, arg)
		}
	}
	if on {
		out = append(out, "--nsgo-fps", "--"+DiagnosticFlag)
	}
	return append(out, args[end:]...)
}

// restartInDiagnosticMode restarts with diagnostic mode's flags.
func (a *App) restartInDiagnosticMode(cx *core.Scope) {
	if !desktop.IsAvailable(cx) {
		a.showToast(locales.SettingsDevDiagnosticUnavailable(cx))
		return
	}
	desktop.RequestRestartWith(cx, func(args []string) []string { return withDiagnosticFlags(args, true) })
}

// restartInNormalMode stops the recording off the engine goroutine, because
// the final heap snapshot forces a garbage collection, then exports
// diagnostics and restarts whether or not they were saved.
func (a *App) restartInNormalMode(cx *core.Scope) {
	if a.diagnosticState.Get() != diagnosticOn || a.diagnosticsExporting.Get() {
		return
	}
	a.diagnosticState.Set(diagnosticLeaving)
	go func() {
		err := a.StopProfileRecording()
		cx.Post(func() {
			if err != nil {
				a.showToast(locales.SettingsDevDiagnosticFailed(cx, err.Error()))
			}
			a.exportDiagnostics(cx, func(ok bool) {
				if !ok {
					a.diagnosticState.Set(diagnosticOn)
					return
				}
				desktop.RequestRestartWith(cx, func(args []string) []string { return withDiagnosticFlags(args, false) })
			})
		})
	}()
}

// diagnosticBanner is a top-center accent pill shown in diagnostic mode, so
// the run is visibly not in its normal state. Pressing it opens Developer
// settings, where the app can restart in normal mode.
func (a *App) diagnosticBanner(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.diagnosticState != nil && a.diagnosticState.Get() != diagnosticOff },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					PointerEvents:  core.PointerEventsNone,
				},
				Children: []core.Node{
					core.View{
						OnPress:       func(core.PressEvent) { a.openSettingsTab("development") },
						PointerEvents: core.PointerEventsOn,
						StyleFunc: func() core.Style {
							p := a.roles()
							return core.Style{
								Background:   p.Accent,
								Cursor:       core.CursorPointer,
								CornerRadius: uiPt(999),
								Padding:      edgesXY(uiPt(14), uiPt(6)),
								Margin:       core.Edges{Top: uiPt(12)},
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          uiPt(8),
								Hover:        &core.Style{Background: p.AccentHover},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CircleDot(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: uiPt(13), Color: a.roles().OnAccent}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.DiagnosticBanner(cx) },
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.roles().OnAccent,
										FontSize:   uiPt(13),
										FontWeight: core.FontWeightMedium,
									}
								},
							},
						},
					},
				},
			}
		},
	}
}

// openLogsFolder opens the logs directory in the system file manager.
func (a *App) openLogsFolder(cx *core.Scope) {
	dir := a.dirs.Logs
	if dir == "" {
		a.showToast(locales.SettingsAboutOpenLogsUnavailable(cx))
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.showToast(locales.SettingsAboutOpenLogsFailed(cx, err.Error()))
		return
	}
	cx.OpenFile(core.SharedFile{Path: dir}, func(opened bool, err error) {
		switch {
		case err != nil:
			a.showToast(locales.SettingsAboutOpenLogsFailed(cx, err.Error()))
		case !opened:
			a.showToast(locales.SettingsAboutOpenLogsUnavailable(cx))
		}
	})
}

// diagState holds diagnostics export state and exitReport, the report the
// last launch left when it crashed or was killed, until the user saves or
// dismisses it. Transient toasts cover its toast.
type diagState struct {
	exitReport           *core.Signal[*applog.ExitReport]
	exitReportAtStart    *applog.ExitReport
	exitReportSaving     bool
	startupCrashes       []applog.Crash
	diagnosticsExporting *core.Signal[bool]
	diagnosticState      *core.Signal[diagnosticState]
	profileMu            sync.Mutex
	diagnosticSince      time.Time
	profileRec           *profiling.Recorder
}
