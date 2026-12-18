// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic"
	"crychic/assets"
	"crychic/internal/config"
	"crychic/internal/locales"
)

const (
	// The first check waits for startup to settle.
	updateFirstCheck    = 30 * time.Second
	updateCheckInterval = 24 * time.Hour
)

// updateState is what Crychic shows of its own updates, which it checks for
// itself rather than through NSGo's alerts.
type updateState struct {
	// offer is the newer release the last check found, nil for none.
	offer *core.Signal[*updater.Update]
	// checking is a check in flight; upToDate says the last manual one found nothing.
	checking, upToDate *core.Signal[bool]
	autoCheck          *core.Signal[bool]
}

func (a *App) initUpdates(cx *core.Scope, prefs config.Preferences) {
	a.update = updateState{
		offer:     core.NewSignal[*updater.Update](cx, nil),
		checking:  core.NewSignal(cx, false),
		upToDate:  core.NewSignal(cx, false),
		autoCheck: core.NewSignal(cx, !prefs.NoUpdateChecks),
	}
	if !a.updatesSelf(cx) {
		return
	}
	var scheduled func()
	scheduled = func() {
		if a.update.autoCheck.GetUntracked() {
			a.checkForUpdate(cx, true)
		}
		cx.AfterFunc(updateCheckInterval, scheduled)
	}
	cx.AfterFunc(updateFirstCheck, scheduled)
}

// updatesSelf reports whether this copy updates itself from its channel's feed.
func (a *App) updatesSelf(cx *core.Scope) bool {
	return crychic.Channel != "" && updater.Status(cx).Capability.Channels
}

func (a *App) setUpdateAutoCheck(on bool) {
	a.update.autoCheck.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) { p.NoUpdateChecks = !on })
}

// checkForUpdate finds a newer release; a manual check also says when there is none or it failed.
func (a *App) checkForUpdate(cx *core.Scope, background bool) {
	if a.update.checking.GetUntracked() {
		return
	}
	a.update.checking.Set(true)
	a.update.upToDate.Set(false)
	updater.Find(cx, background, func(u updater.Update) {
		a.update.checking.Set(false)
		switch {
		case u.Found():
			a.update.offer.Set(&u)
		case background:
		case u.Err != nil:
			a.showToast(locales.UpdateCheckFailed(cx))
		default:
			a.update.offer.Set(nil)
			a.update.upToDate.Set(true)
		}
	})
}

// updatePhase is the in-app update's download state.
func (a *App) updatePhase(cx *core.Scope) updater.Phase { return updater.Status(cx).Phase }

// updateListed reports whether the downloads list shows the update.
func (a *App) updateListed(cx *core.Scope) bool {
	return a.update.offer.Get() != nil || a.updatePhase(cx) != updater.PhaseIdle
}

// updateProgress is the update download's share done, 0 to 100.
func (a *App) updateProgress(cx *core.Scope) float32 {
	st := updater.Status(cx)
	if st.Total <= 0 {
		return 0
	}
	return min(float32(st.Loaded)*100/float32(st.Total), 100)
}

func (a *App) downloadUpdate(cx *core.Scope) {
	u := a.update.offer.GetUntracked()
	if u == nil {
		return
	}
	updater.Download(cx, *u, func(err error) {
		if err != nil {
			a.showToast(locales.UpdateDownloadFailed(cx))
		}
	})
}

// updateVersion returns the offered or staged release version, or "" if unknown.
func (a *App) updateVersion(cx *core.Scope) string {
	if u := a.update.offer.Get(); u != nil && u.Version != "" {
		return u.Version
	}
	return updater.Status(cx).Available.Version
}

// updateRowButton renders a compact inline action button suited for list cards.
func (a *App) updateRowButton(label func() string, kind adwButtonKind, onPress func()) core.Node {
	return nsui.Button{
		TextFunc:  label,
		TextStyle: core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
		Variant:   kind.variant(),
		Style:     core.Style{Height: core.Pt(28), CornerRadius: 7, FlexShrink: core.NoShrink},
		OnPress:   onPress,
	}
}

// updateRow is the update's entry at the top of the downloads list.
func (a *App) updateRow(cx *core.Scope) core.Node {
	title := func() string {
		if v := a.updateVersion(cx); v != "" {
			return v
		}
		if a.updatePhase(cx) == updater.PhaseReady {
			return locales.UpdateReadyTitle(cx)
		}
		return locales.UpdateDetailsTitle(cx)
	}
	subtitle := func() string {
		st := updater.Status(cx)
		switch st.Phase {
		case updater.PhaseDownloading:
			if st.Total > 0 {
				return locales.DlProgress(cx, formatByteSize(st.Loaded), formatByteSize(st.Total), fmt.Sprintf("%.0f", a.updateProgress(cx)))
			}
			return locales.AttachDownloading(cx)
		case updater.PhaseInstalling:
			return locales.UpdateInstalling(cx)
		case updater.PhaseReady:
			return locales.UpdateReadyRow(cx)
		}
		if u := a.update.offer.Get(); u != nil && u.Size > 0 {
			return locales.UpdateRowAvailable(cx, formatByteSize(u.Size))
		}
		return locales.UpdateDetailsTitle(cx)
	}
	return withTestID(core.View{
		OnPress: func(core.PressEvent) {
			if a.update.offer.GetUntracked() != nil {
				a.downloadsOpen.Set(false)
				a.openUpdateDetails(cx)
			}
		},
		StyleFunc: func() core.Style {
			p := a.roles()
			st := core.Style{
				Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10,
				Padding: edgesXY(12, 10), CornerRadius: 10,
				Background: p.Card, BorderWidth: 1, BorderColor: p.Border,
			}
			if a.update.offer.Get() != nil {
				st.Cursor = core.CursorPointer
				st.Hover = &core.Style{Background: p.Hover}
			}
			return st
		},
		Children: []core.Node{
			core.SVGView{
				SVG:   assets.AppLogo(),
				Style: core.Style{Width: core.Pt(34), Height: core.Pt(34), FlexShrink: core.NoShrink},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 3},
				Children: []core.Node{
					core.Text{
						ContentFunc:   title,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.roles().Text}
						},
					},
					core.Text{
						ContentFunc:   subtitle,
						MaxLines:      1,
						EllipsizeMode: core.EllipsizeTail,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 11.5, Color: a.roles().TextMuted, FontVariant: core.FontTabularNums}
						},
					},
				},
			},
			core.Show{
				When: func() bool {
					p := a.updatePhase(cx)
					return p == updater.PhaseDownloading || p == updater.PhaseInstalling
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.updatePhase(cx) == updater.PhaseInstalling },
								Then: func(cx *core.Scope) core.Node {
									return nsui.Spinner{Size: 16, LineWidth: 2, Tint: func() core.Color { return a.roles().Accent }}
								},
								Else: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value:         func() float32 { return a.updateProgress(cx) },
										Indeterminate: func() bool { return updater.Status(cx).Total <= 0 },
										Size:          20,
										LineWidth:     2.2,
										Tint:          func() core.Color { return a.roles().Accent },
									}
								},
							},
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return a.updatePhase(cx) == updater.PhaseReady },
						Then: func(cx *core.Scope) core.Node {
							return a.updateRowButton(func() string { return locales.UpdateRestart(cx) }, adwButtonSuggested, func() {
								a.downloadsOpen.Set(false)
								a.update.restartAsk.Set(true)
							})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool {
									u := a.update.offer.Get()
									return u != nil && (u.Size > 0 || u.Page != "")
								},
								Then: func(cx *core.Scope) core.Node {
									return a.updateRowButton(func() string { return locales.UpdateDownload(cx) }, adwButtonRegular, func() {
										u := a.update.offer.GetUntracked()
										if u == nil {
											return
										}
										if u.Size > 0 {
											a.downloadUpdate(cx)
										} else if u.Page != "" {
											cx.OpenURL(u.Page, nil)
										}
									})
								},
							}
						},
					}
				},
			},
		},
	}, "downloads-update")
}

// updateWaiting reports an update the user has not acted on: found and not downloading, or downloaded and not installed.
func (a *App) updateWaiting(cx *core.Scope) bool {
	switch a.updatePhase(cx) {
	case updater.PhaseIdle:
		return a.update.offer.Get() != nil
	case updater.PhaseReady:
		return true
	}
	return false
}
