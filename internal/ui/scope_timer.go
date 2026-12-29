// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// scopeTimer owns one replaceable timer on the UI goroutine. Both cleanup
// and scheduling belong to cx, even inside a transient effect or handler.
type scopeTimer struct {
	cx   *core.Scope
	stop func() bool
	gen  uint64
}

func newScopeTimer(cx *core.Scope) *scopeTimer {
	t := &scopeTimer{cx: cx}
	cx.Run(func() { cx.Cleanup(t.Cancel) })
	return t
}

func (t *scopeTimer) After(d time.Duration, fn func()) {
	t.Cancel()
	if t.cx.Disposed() {
		return
	}
	gen := t.gen
	t.cx.Run(func() {
		t.stop = t.cx.AfterFunc(d, func() {
			if gen != t.gen || t.cx.Disposed() {
				return
			}
			t.stop = nil
			fn()
		})
	})
}

func (t *scopeTimer) Cancel() {
	if t.stop != nil {
		t.gen++
		t.stop()
		t.stop = nil
	}
}

func (t *scopeTimer) Active() bool { return t.stop != nil }

// newDelayedFlag follows active, delaying only the change to true.
func newDelayedFlag(cx *core.Scope, delay time.Duration, active func() bool) *core.Signal[bool] {
	visible := core.NewSignal(cx, false)
	timer := newScopeTimer(cx)
	core.Watch(cx, active, func(on bool) {
		if !on || delay <= 0 {
			timer.Cancel()
			visible.Set(on)
			return
		}
		timer.After(delay, func() { visible.Set(true) })
	})
	return visible
}
