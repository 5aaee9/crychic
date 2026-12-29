// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/custody"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/theme"
)

func (s *settingsState) installSectionEffects() {
	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() && s.showDevices() && s.app.ownDevices.list.GetUntracked() == nil {
			s.refreshDevices()
		}
	})

	s.cx.Effect(func() {
		if !s.app.settingsOpen.Get() {
			return
		}
		target := s.activeFontTarget()
		if target == "" {
			return
		}
		s.cx.Untrack(func() {
			if s.fonts.lastTarget != target {
				s.fonts.lastTarget = target
				s.fonts.query.Set("")
				s.fonts.monoAll.Set(false)
			}
			s.ensureSystemFonts()
		})
	})

	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() && s.activeSection() == "account" && !s.showSettingsSubpage() {
			s.cx.Untrack(func() {
				if s.app.accountVia() == nil {
					s.app.refreshAccount(s.cx)
				}
			})
		}
	})

	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() && s.showServer() {
			s.app.refreshServerInfo(s.cx, s.serverView)
		}
	})

	type localSecurityTrigger struct {
		open       bool
		active     bool
		hasManager bool
		hasService bool
		protection custody.LocalCredentialProtection
		accountRev uint64
		migrating  bool
	}
	localSecurityKey := core.NewMemo(s.cx, func() localSecurityTrigger {
		s.app.observeService()
		return localSecurityTrigger{
			open:       s.app.settingsOpen.Get(),
			active:     s.activeSection() == "privacy" || s.showLocalSecuritySubpage(),
			hasManager: s.app.accounts != nil,
			hasService: s.app.matrix != nil,
			protection: s.app.localCredentialProtection(),
			accountRev: s.app.accountRev.Get(),
			migrating:  s.app.isMigratingEncryption(),
		}
	})
	s.cx.Effect(func() {
		k := localSecurityKey.Get()
		if k.open && k.active && !k.migrating {
			s.cx.Untrack(s.refreshLocalSecurity)
		}
	})
}

func (s *settingsState) refreshDevices() {
	s.app.refreshOwnDevices(s.cx)
}

func (a *App) setDeveloperMode(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.DeveloperMode = on })
}

// setLogLevel applies level at once and saves it for later launches.
func (a *App) setLogLevel(level zerolog.Level) {
	a.applyLogLevel(level)
	a.savePrefs(func(p *config.Preferences) { p.LogLevel = level.String() })
}

func (a *App) applyLogLevel(level zerolog.Level) {
	zerolog.SetGlobalLevel(level)
	a.logLevel.Set(level)
}

func (a *App) setShowProperties(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.ShowProperties = on })
}

func (a *App) canShowProperties() bool {
	return a.developerMode != nil && a.developerMode.Get() &&
		a.showProperties != nil && a.showProperties.Get()
}

func (a *App) setPrivateReadReceipts(on bool) {
	if a.privateReadReceipts == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.PrivateReadReceipts = on
	})
}

func (a *App) setSendTypingNotifications(on bool) {
	if a.disableTypingNotifications == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DisableTypingNotifications = !on
	})
}

func (a *App) setRedactReports(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.KeepIdentifiersInReports = !on })
}

// redactReports reports whether exported diagnostics and crash reports
// replace identifiers.
func (a *App) redactReports() bool {
	return a.keepIdentifiersInReports == nil || !a.keepIdentifiersInReports.Get()
}

func (a *App) showBackgroundAccountUnreadBadge() bool {
	return a.hideBackgroundAccountUnreadBadge == nil || !a.hideBackgroundAccountUnreadBadge.Get()
}

func (a *App) setShowBackgroundAccountUnreadBadge(on bool) {
	a.savePrefs(func(p *config.Preferences) { p.HideBackgroundAccountUnreadBadge = !on })
}

func (a *App) setNeverSendToUnverified(on bool) {
	if a.neverSendUnverified == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.NeverSendToUnverifiedDevices = on
	})
}

func (a *App) setDirectCallPolicy(policy config.DirectCallPolicy) {
	if a.directCalls == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DirectCalls.Policy = policy
	})
}

func (a *App) setDirectCallPreferDirect(on bool) {
	if a.directCalls == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DirectCalls.PreferDirect = on
	})
}

func (a *App) setDirectCallAlongside(on bool) {
	if a.directCalls == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DirectCalls.AllowAlongside = on
	})
}

func (a *App) setDirectCallRelayOnly(on bool) {
	if a.directCalls == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DirectCalls.RelayOnly = on
	})
}

func (a *App) setURLPreviews(on bool) {
	if a.disableURLPreviews == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.DisableURLPreviews = !on
	})
}

func (a *App) setURLPreviewsInEncrypted(on bool) {
	if a.urlPreviewsInEncrypted == nil {
		return
	}
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.URLPreviewsInEncrypted = on
	})
}

func (s *settingsState) blockInvitesValue() bool {
	if p := s.pendingBlockInvites.Get(); p != nil {
		return *p
	}
	return s.accountSnapshot().BlockInvites
}

func (s *settingsState) setBlockInvites(on bool) {
	svc := s.app.matrix
	set := s.app.setBlockInvitesFn
	if set == nil && svc != nil {
		set = svc.SetBlockInvites
	}
	if set == nil {
		return
	}
	if runScopedOp(s.cx, scopedOpOptions{
		Busy:    s.savingBlockInvites,
		Guard:   s.app.sameMatrix(svc),
		Finally: func() { s.pendingBlockInvites.Set(nil) },
		Work:    func(ctx context.Context) error { return set(ctx, on) },
		OnDone: func(err error) {
			if err != nil {
				s.app.showErrorToast(err, locales.SettingsPrivacyBlockInvitesFailed(s.cx, formatMatrixError(locales.For(s.cx), err)))
			}
		},
	}) {
		s.pendingBlockInvites.Set(&on)
	}
}

func (s *settingsState) formatCacheLimit(mb int) string {
	if mb == config.MediaCacheUnlimited {
		return locales.SettingsStorageNoLimit(s.cx)
	}
	if mb >= 1024 && mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

type settledSliderRowConfig struct {
	testID    string
	title     func() string
	source    *core.Memo[int]
	stops     []int
	stopIndex func(int) int
	settle    time.Duration
	disabled  func() bool
	onCommit  func(int)
	onSettle  func()
}

// settledSliderRow renders a stop-based slider that shows drag changes at once,
// waits for the settle window before committing, tracks external updates to
// source, and commits only an un-superseded user drag on unmount.
func (s *settingsState) settledSliderRow(cx *core.Scope, cfg settledSliderRowConfig) core.Node {
	a := s.app
	lastCommitted := cfg.source.GetUntracked()
	pending := lastCommitted
	dirty := false
	shown := core.NewSignal(cx, pending)
	settle := newScopeTimer(cx)

	commit := func() bool {
		settle.Cancel()
		if !dirty {
			return false
		}
		dirty = false
		cur := cfg.source.GetUntracked()
		if cur != lastCommitted || pending == cur {
			lastCommitted = cur
			return false
		}
		lastCommitted = pending
		cfg.onCommit(pending)
		return true
	}

	cx.Effect(func() {
		v := cfg.source.Get()
		if v == lastCommitted {
			return
		}
		lastCommitted = v
		settle.Cancel()
		dirty = false
		pending = v
		shown.Set(v)
	})

	// Leaving the page mid-drag still keeps the last stop.
	cx.Cleanup(func() { commit() })
	label := func(v float64) string { return s.formatCacheLimit(cfg.stops[int(math.Round(v))]) }
	dim := func() core.Opacity {
		if cfg.disabled != nil && cfg.disabled() {
			return core.Alpha(0.45)
		}
		return core.Alpha(1)
	}
	return a.settingsAnchor(cx, cfg.title, core.View{
		Style: core.Style{Padding: edgesXY(uiPt(14), uiPt(8))},
		Children: []core.Node{
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: uiPt(6)}, Children: []core.Node{
				core.Text{ContentFunc: cfg.title, StyleFunc: func() core.Style {
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: uiPt(13.5), FontWeight: core.FontWeightMedium, Color: theme.ColorText, Opacity: dim()}
				}},
				core.Text{
					ContentFunc: func() string { return s.formatCacheLimit(shown.Get()) },
					StyleFunc: func() core.Style {
						return core.Style{TextAlign: core.TextAlignRight, FontSize: uiPt(13.5), FontVariant: core.FontTabularNums, Color: theme.ColorTextSecondary, Opacity: dim()}
					},
				},
			}},
			nsui.Slider{
				TestID:    cfg.testID,
				Min:       0,
				Max:       float64(len(cfg.stops) - 1),
				Step:      1,
				LabelFunc: cfg.title,
				ValueText: label,
				Value:     func() float64 { return float64(cfg.stopIndex(shown.Get())) },
				Disabled:  cfg.disabled,
				OnChange: func(v float64) {
					mb := cfg.stops[int(math.Round(v))]
					if mb == pending {
						return
					}
					pending = mb
					dirty = true
					shown.Set(mb)
					settle.After(cfg.settle, func() {
						if commit() && cfg.onSettle != nil {
							cfg.onSettle()
						}
					})
				},
			},
		},
	}, true)
}

// logOut logs out the active account (or cancels a pending add-account flow),
// then runs done and shows a toast.
func (a *App) logOut(cx *core.Scope, done func()) {
	a.logOutAccount(cx, "", done)
}

func (a *App) logOutSingle(cx *core.Scope, done func()) {
	if cx == nil || cx.Disposed() {
		return
	}
	a.runMatrixOp(a.chatRootScope(), matrixOp{
		Busy: a.loggingOut,
		Work: func(ctx context.Context, svc *matrix.Service) error { return svc.Logout(ctx) },
		OnDone: func(error) {
			if cx.Disposed() {
				return
			}
			message := locales.CommonLoggedOut(cx)
			if done != nil {
				done()
			}
			a.showToast(message)
		},
	})
}
