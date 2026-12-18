// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"

	"crychic"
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
