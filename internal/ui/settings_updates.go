// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic"
	"crychic/internal/locales"
)

// updateChannels are the updater channels in order of stability; "" is the
// default stream, which carries releases.
var updateChannels = []string{"", "beta", "canary"}

func updateChannelLabel(cx *core.Scope, channel string) string {
	switch channel {
	case "beta":
		return locales.SettingsUpdateChannelBeta(cx)
	case "canary":
		return locales.SettingsUpdateChannelCanary(cx)
	}
	return locales.SettingsUpdateChannelStable(cx)
}

const releasesURL = "https://github.com/crychic-dev/crychic/releases"

// updateManagerGuide tells how the copy a package manager owns updates.
func updateManagerGuide(cx *core.Scope, manager string) string {
	switch manager {
	case "Nix":
		return locales.SettingsUpdateGuideNix(cx)
	case "Flatpak":
		return locales.SettingsUpdateGuideFlatpak(cx)
	case "Homebrew":
		return locales.SettingsUpdateGuideHomebrew(cx)
	case "Snap":
		return locales.SettingsUpdateGuideSnap(cx)
	case "dpkg":
		return locales.SettingsUpdateGuideDpkg(cx)
	case "pacman":
		return locales.SettingsUpdateGuidePacman(cx)
	case "rpm":
		return locales.SettingsUpdateGuideRpm(cx)
	}
	return locales.SettingsUpdateGuideSystem(cx)
}

// updatesGroup says how this copy updates: through its release channel, a
// package manager, or not at all for a development build.
func (s *settingsState) updatesGroup(cx *core.Scope) core.Node {
	// Mobile copies update through their store or installer, so main
	// configures no updater there.
	if isMobilePlatform(cx) {
		return nil
	}
	group := func(rows ...core.Node) core.Node {
		return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsUpdates(cx) }, nil, rows...)
	}
	if crychic.Channel == "" {
		return group(withTestID(s.app.adwActionRowFunc(cx,
			func() string { return locales.SettingsUpdateDevelopment(cx) },
			func() string { return locales.SettingsUpdateDevelopmentDesc(cx) },
			nil, nil,
		), "settings-update-development"))
	}
	return core.Show{
		When: func() bool { return updater.Status(cx).Capability.Channels },
		Then: s.updateChannelGroup,
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					m := updater.Status(cx).Capability.Managed
					return m == updater.ManagedStore || m == updater.ManagedChannel
				},
				Then: func(cx *core.Scope) core.Node {
					return group(withTestID(s.app.adwActionRowFunc(cx,
						func() string {
							if manager := updater.Status(cx).Capability.Store; manager != "" {
								return locales.SettingsUpdateManagedBy(cx, manager)
							}
							return locales.SettingsUpdateManagedBySystem(cx)
						},
						func() string { return updateManagerGuide(cx, updater.Status(cx).Capability.Store) },
						nil, nil,
					), "settings-update-managed"))
				},
				Else: func(cx *core.Scope) core.Node {
					return group(withTestID(s.app.adwActionRowFunc(cx,
						func() string { return locales.SettingsUpdateUnavailable(cx) },
						func() string { return locales.SettingsUpdateUnavailableDesc(cx) },
						s.app.adwExternalLinkIcon(),
						func() { cx.OpenURL(releasesURL, nil) },
					), "settings-update-unavailable"))
				},
			}
		},
	}
}

// updateChannelGroup is for copies that update themselves from a feed.
func (s *settingsState) updateChannelGroup(cx *core.Scope) core.Node {
	a := s.app
	items := make([]core.Node, 0, len(updateChannels))
	for _, channel := range updateChannels {
		ch := channel
		items = append(items, s.app.adwContextMenuRadioItemFunc(
			nil,
			func() string { return updateChannelLabel(cx, ch) },
			func() bool { return updater.Status(cx).Channel == ch },
			func() { a.setUpdateChannel(cx, ch) },
		))
	}
	return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsUpdates(cx) }, nil,
		s.app.adwComboRowFunc(cx,
			func() string { return locales.SettingsUpdateChannel(cx) },
			func() string { return updateChannelLabel(cx, updater.Status(cx).Channel) },
			nil,
			"settings-update-channel",
			items...,
		),
		s.app.lockableSwitch(cx, "updates.check", s.app.adwSwitchRowFunc(cx,
			func() string { return locales.SettingsUpdateAutomatic(cx) },
			nil,
			a.update.autoCheck.Get,
			nil,
			a.setUpdateAutoCheck,
		), func() string { return locales.SettingsUpdateAutomatic(cx) }),
		withTestID(s.app.adwActionRowFunc(cx,
			func() string {
				switch a.updatePhase(cx) {
				case updater.PhaseDownloading:
					return locales.AttachDownloading(cx)
				case updater.PhaseInstalling:
					return locales.UpdateInstalling(cx)
				case updater.PhaseReady:
					return locales.UpdateReadyTitle(cx)
				}
				if a.update.offer.Get() != nil {
					return locales.UpdateDetailsTitle(cx)
				}
				return locales.SettingsUpdateCheck(cx)
			},
			func() string {
				st := updater.Status(cx)
				switch st.Phase {
				case updater.PhaseDownloading:
					if st.Total > 0 {
						return locales.DlProgress(cx, formatByteSize(st.Loaded), formatByteSize(st.Total), fmt.Sprintf("%.0f", a.updateProgress(cx)))
					}
					return a.updateVersion(cx)
				case updater.PhaseInstalling:
					return a.updateVersion(cx)
				case updater.PhaseReady:
					if v := a.updateVersion(cx); v != "" {
						return v + " · " + locales.UpdateReadyRow(cx)
					}
					return locales.UpdateReadyRow(cx)
				}
				switch u := a.update.offer.Get(); {
				case a.update.checking.Get():
					return locales.UpdateChecking(cx)
				case u != nil:
					if u.Size > 0 {
						return u.Version + " · " + formatByteSize(u.Size)
					}
					return u.Version
				case a.update.upToDate.Get():
					return locales.UpdateUpToDate(cx)
				case !st.LastCheck.IsZero():
					return locales.SettingsUpdateLastChecked(cx, locales.DateMonthDayTime(cx, st.LastCheck.Local()))
				}
				return ""
			},
			core.Show{
				When: func() bool { return a.updatePhase(cx) == updater.PhaseDownloading },
				Then: func(cx *core.Scope) core.Node {
					return adwRowTrailingIcon(nsui.ProgressRing{
						Value:         func() float32 { return a.updateProgress(cx) },
						Indeterminate: func() bool { return updater.Status(cx).Total <= 0 },
						Size:          uiPt(18),
						LineWidth:     uiPt(2.2),
						Tint:          func() core.Color { return a.roles().Accent },
					})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool {
							return a.update.checking.Get() || a.updatePhase(cx) == updater.PhaseInstalling
						},
						Then: func(cx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool {
									return a.updatePhase(cx) == updater.PhaseReady || a.update.offer.Get() != nil
								},
								Then: func(cx *core.Scope) core.Node { return a.adwChevronIcon() },
								Else: func(cx *core.Scope) core.Node {
									return adwRowTrailingIcon(core.Icon{
										SVG: lucide.RotateCw(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: uiPt(15), Color: a.roles().TextSecondary}
										},
									})
								},
							}
						},
					}
				},
			},
			func() {
				switch a.updatePhase(cx) {
				case updater.PhaseInstalling:
					return
				case updater.PhaseDownloading:
					a.downloadsOpen.Set(true)
					return
				case updater.PhaseReady:
					a.update.restartAsk.Set(true)
					return
				}
				if a.update.offer.GetUntracked() != nil {
					a.openUpdateDetails(cx)
					return
				}
				a.checkForUpdate(cx, false)
			},
		), "settings-update-check"),
	)
}
