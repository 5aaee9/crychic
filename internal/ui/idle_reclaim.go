// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/memstat"
)

// Idle reclaim gives memory back to the OS in pauses the user does not
// notice: a while after the window went to the background or lost the
// focus, or after a minute without input. The collection it runs stops
// the UI for well under a millisecond, but returned pages fault back in
// as the heap grows again, so it runs once per pause, never during a call.
const (
	reclaimAfterBackground = 10 * time.Second
	reclaimAfterInactive   = 30 * time.Second
	reclaimAfterQuiet      = time.Minute
	// reclaimMinBytes skips a pause that would give back too little to matter.
	reclaimMinBytes = 32 << 20
)

// reclaimScene is what decides whether memory goes back now.
type reclaimScene struct {
	lifecycle core.Lifecycle
	// quiet is the time since the last input or lifecycle change.
	quiet  time.Duration
	inCall bool
	// active reports input or a lifecycle change since the last reclaim.
	active bool
}

// reclaimWait returns how much longer s must last before memory goes back,
// 0 for now, or false when this pause gives nothing back.
func reclaimWait(s reclaimScene) (time.Duration, bool) {
	if s.inCall || !s.active {
		return 0, false
	}
	need := reclaimAfterQuiet
	switch s.lifecycle {
	case core.LifecycleBackground:
		need = reclaimAfterBackground
	case core.LifecycleInactive:
		need = reclaimAfterInactive
	}
	return max(need-s.quiet, 0), true
}

// idleReclaim is the reclaim schedule, touched on the graph goroutine only.
type idleReclaim struct {
	lifecycle      core.Lifecycle
	lifecycleSince time.Time
	last           time.Time // the last reclaim
	stop           func() bool
	// parked waits for input to schedule the next check.
	parked bool
	wake   func()
}

// watchIdleReclaim gives memory back in the pauses reclaimWait picks while
// the preference allows it.
func (a *App) watchIdleReclaim(cx *core.Scope) {
	r := &a.reclaim
	cancel := func() {
		if r.stop != nil {
			r.stop()
			r.stop = nil
		}
	}
	var check func()
	check = func() {
		r.stop = nil
		lastInput := time.Unix(0, a.activity.last.Load())
		activity := r.lifecycleSince
		if lastInput.After(activity) {
			activity = lastInput
		}
		wait, ok := reclaimWait(reclaimScene{
			lifecycle: r.lifecycle,
			quiet:     time.Since(activity),
			inCall:    a.activeCall != nil && a.activeCall.GetUntracked().Active(),
			active:    activity.After(r.last),
		})
		switch {
		case !ok:
			r.parked = true
		case wait > 0:
			r.stop = cx.AfterFunc(wait, check)
		default:
			r.last = time.Now()
			r.parked = true
			if memstat.ReclaimableHeap() >= reclaimMinBytes {
				go memstat.Reclaim()
			}
		}
	}
	r.wake = func() {
		r.parked = false
		cancel()
		check()
	}
	cx.Effect(func() {
		lifecycle := cx.Env().Lifecycle()
		enabled := a.idleReclaimEnabled.Get()
		cx.Untrack(func() {
			if lifecycle != r.lifecycle || r.lifecycleSince.IsZero() {
				r.lifecycle, r.lifecycleSince = lifecycle, time.Now()
			}
			cancel()
			r.parked = false
			if enabled {
				check()
			}
		})
	})
	cx.Cleanup(func() {
		cancel()
		r.parked = false
		r.wake = nil
	})
}
