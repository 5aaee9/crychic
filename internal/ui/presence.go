// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/internal/config"
)

// inputActivity is the auto-away fallback where the system idle time is
// unreadable: input handlers only stamp last, and one timer per timeout
// decides idleness. idle and wake are touched on the graph goroutine only.
type inputActivity struct {
	last atomic.Int64 // UnixNano of the latest in-app input
	idle bool
	wake func()
}

// noteInput records in-app input. It runs on every pointer move, so it only
// stamps the time unless the user is coming back from idle.
func (a *App) noteInput() {
	a.activity.last.Store(time.Now().UnixNano())
	if a.activity.idle && a.activity.wake != nil {
		a.activity.wake()
	}
}

func (a *App) setPresencePrefs(mode config.PresenceMode, autoAwayMinutes int) {
	snap := a.accountPrefs().Save(func(p *config.AccountPreferences) {
		p.PresenceMode = mode
		p.AutoAwayMinutes = autoAwayMinutes
	})
	a.presenceMode.Set(snap.PresenceMode)
	a.autoAwayMinutes.Set(snap.AutoAwayMinutes)
}

// trackIdle reports the user away to matrix after each account's auto-away
// timeout without input. Where the system idle time is unreadable it falls back
// to input in the app's window.
func (a *App) trackIdle(cx *core.Scope) {
	cx.Effect(func() {
		if a.startupState != nil {
			_ = a.startupState.Get()
		}
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		_ = a.presenceMode.Get()
		_ = a.autoAwayMinutes.Get()

		type idleTarget struct {
			threshold time.Duration
			setIdle   func(bool)
		}
		var targets []idleTarget
		if a.accounts != nil {
			for _, sess := range a.accounts.Sessions() {
				if sess == nil || sess.Service == nil {
					continue
				}
				svc := sess.Service
				svc.SetIdle(false)
				p := sess.Prefs.Get()
				if p.PresenceMode == config.PresenceAutomatic && p.AutoAwayMinutes > 0 {
					targets = append(targets, idleTarget{
						threshold: time.Duration(p.AutoAwayMinutes) * time.Minute,
						setIdle:   svc.SetIdle,
					})
				}
			}
		} else if a.matrix != nil {
			a.matrix.SetIdle(false)
			if minutes := a.autoAwayMinutes.Get(); a.presenceMode.Get() == config.PresenceAutomatic && minutes > 0 {
				targets = append(targets, idleTarget{
					threshold: time.Duration(minutes) * time.Minute,
					setIdle:   a.matrix.SetIdle,
				})
			}
		}
		if len(targets) == 0 {
			return
		}
		if desktop.CanReadIdleTime(cx) {
			var stops []func()
			for _, t := range targets {
				stops = append(stops, desktop.WatchIdle(cx, t.threshold, t.setIdle))
			}
			cx.Cleanup(func() {
				for _, stop := range stops {
					stop()
				}
			})
			return
		}

		// Fallback to in-app input tracking using the minimum threshold across targets.
		minThreshold := targets[0].threshold
		for _, t := range targets[1:] {
			if t.threshold < minThreshold {
				minThreshold = t.threshold
			}
		}
		var stop func() bool
		var check func()
		check = func() {
			since := time.Duration(time.Now().UnixNano() - a.activity.last.Load())
			var nextWait time.Duration
			anyIdle := false
			for _, t := range targets {
				if since >= t.threshold {
					t.setIdle(true)
					anyIdle = true
				} else if rem := t.threshold - since; nextWait == 0 || rem < nextWait {
					nextWait = rem
				}
			}
			a.activity.idle = anyIdle
			if nextWait > 0 {
				stop = cx.AfterFunc(nextWait, check)
			}
		}
		a.activity.wake = func() {
			a.activity.idle = false
			for _, t := range targets {
				t.setIdle(false)
			}
			stop = cx.AfterFunc(minThreshold, check)
		}
		a.activity.last.Store(time.Now().UnixNano())
		stop = cx.AfterFunc(minThreshold, check)
		cx.Cleanup(func() {
			if stop != nil {
				stop()
			}
			a.activity.idle = false
			a.activity.wake = nil
		})
	})
}
