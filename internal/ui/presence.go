// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/internal/config"
	"crychic/internal/matrix"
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
	if a.reclaim.parked && a.reclaim.wake != nil {
		a.reclaim.wake()
	}
}

func (a *App) setPresencePrefs(mode config.PresenceMode, autoAwayMinutes int) {
	a.saveAccountPrefs(func(p *config.AccountPreferences) {
		p.PresenceMode = mode
		p.AutoAwayMinutes = autoAwayMinutes
	})
}

type idleTarget struct {
	svc       *matrix.Service
	threshold time.Duration
}

// trackIdle reports the user away to matrix after each account's auto-away
// timeout without input. Where the system idle time is unreadable it falls back
// to input in the app's window.
func (a *App) trackIdle(cx *core.Scope) {
	// Memoize per-account idle targets so high-frequency accountRev bumps from
	// sync, messages, or typing do not reset SetIdle(false) or churn watchers.
	targetsMemo := core.NewMemoFunc(cx, func() []idleTarget {
		if a.startupState != nil {
			_ = a.startupState.Get()
		}
		if a.accountRev != nil {
			_ = a.accountRev.Get()
		}
		mode := a.presenceMode.Get()
		minutes := a.autoAwayMinutes.Get()

		if a.accounts != nil {
			sessions := a.accounts.Sessions()
			out := make([]idleTarget, 0, len(sessions))
			for _, sess := range sessions {
				if sess == nil || sess.Service == nil {
					continue
				}
				p := sess.Prefs.Get()
				var threshold time.Duration
				if p.PresenceMode == config.PresenceAutomatic && p.AutoAwayMinutes > 0 {
					threshold = time.Duration(p.AutoAwayMinutes) * time.Minute
				}
				out = append(out, idleTarget{svc: sess.Service, threshold: threshold})
			}
			return out
		}
		if a.matrix != nil {
			var threshold time.Duration
			if mode == config.PresenceAutomatic && minutes > 0 {
				threshold = time.Duration(minutes) * time.Minute
			}
			return []idleTarget{{svc: a.matrix, threshold: threshold}}
		}
		return nil
	}, slices.Equal[[]idleTarget])

	cx.Effect(func() {
		entries := targetsMemo.Get()
		var targets []idleTarget
		for _, e := range entries {
			if e.svc == nil {
				continue
			}
			e.svc.Presence().SetIdle(false)
			if e.threshold > 0 {
				targets = append(targets, e)
			}
		}
		if len(targets) == 0 {
			return
		}
		if desktop.CanReadIdleTime(cx) {
			var stops []func()
			for _, t := range targets {
				stops = append(stops, desktop.WatchIdle(cx, t.threshold, t.svc.Presence().SetIdle))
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
					t.svc.Presence().SetIdle(true)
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
				t.svc.Presence().SetIdle(false)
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
