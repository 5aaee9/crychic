// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestScopeTimerRearm(t *testing.T) {
	var timer *scopeTimer
	var calls string
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		timer = newScopeTimer(cx)
		timer.After(time.Second, func() { calls += "old" })
		timer.After(2*time.Second, func() {
			if timer.Active() {
				t.Error("timer still active inside callback")
			}
			calls += "new"
			timer.After(time.Second, func() { calls += "again" })
		})
		return core.View{}
	})
	app.Advance(time.Second)
	if calls != "" || !timer.Active() {
		t.Fatalf("at old deadline: calls=%q active=%v", calls, timer.Active())
	}
	app.Advance(time.Second)
	if calls != "new" || !timer.Active() {
		t.Fatalf("after rearm in callback: calls=%q active=%v", calls, timer.Active())
	}
	app.Advance(time.Second)
	if calls != "newagain" || timer.Active() {
		t.Fatalf("after final deadline: calls=%q active=%v", calls, timer.Active())
	}
}

func TestScopeTimerCancel(t *testing.T) {
	var timer *scopeTimer
	calls := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		timer = newScopeTimer(cx)
		timer.After(time.Second, func() { calls++ })
		timer.Cancel()
		timer.Cancel()
		return core.View{}
	})
	app.Advance(2 * time.Second)
	if calls != 0 || timer.Active() {
		t.Fatalf("after cancel: calls=%d active=%v", calls, timer.Active())
	}
}

func TestScopeTimerOwnerDisposed(t *testing.T) {
	var timer *scopeTimer
	calls := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		owner := cx.Child()
		timer = newScopeTimer(owner)
		timer.After(time.Second, func() { calls++ })
		owner.Dispose()
		if timer.Active() {
			t.Error("timer still active after owner disposal")
		}
		timer.After(time.Second, func() { calls++ })
		return core.View{}
	})
	app.Advance(2 * time.Second)
	if calls != 0 || timer.Active() {
		t.Fatalf("after disposal: calls=%d active=%v", calls, timer.Active())
	}
}

func TestScopeTimerSurvivesTransientCaller(t *testing.T) {
	var timer *scopeTimer
	calls := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		timer = newScopeTimer(cx)
		child := cx.Child()
		child.Run(func() {
			timer.After(time.Second, func() { calls++ })
		})
		child.Dispose()
		return core.View{}
	})
	app.Advance(2 * time.Second)
	if calls != 1 || timer.Active() {
		t.Fatalf("after caller disposal: calls=%d active=%v", calls, timer.Active())
	}
}

func TestDelayedFlagActivationAndReset(t *testing.T) {
	var progress *core.Signal[int]
	var visible *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		progress = core.NewSignal(cx, 1)
		visible = newDelayedFlag(cx, time.Second, func() bool { return progress.Get() > 0 })
		return core.View{}
	})
	app.Advance(time.Second - time.Millisecond)
	if visible.Get() {
		t.Fatal("visible before the delay elapsed")
	}
	progress.Set(2)
	app.Advance(time.Millisecond)
	if !visible.Get() {
		t.Fatal("progress while active postponed the deadline")
	}
	progress.Set(0)
	if visible.Get() {
		t.Fatal("still visible after becoming inactive")
	}
}

func TestDelayedFlagEarlyCancel(t *testing.T) {
	var active, visible *core.Signal[bool]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		active = core.NewSignal(cx, false)
		visible = newDelayedFlag(cx, time.Second, active.Get)
		return core.View{}
	})
	active.Set(true)
	app.Advance(time.Second / 2)
	active.Set(false)
	app.Advance(time.Second / 2)
	if visible.Get() {
		t.Fatal("cancelled activation fired")
	}
	active.Set(true)
	app.Advance(time.Second - time.Millisecond)
	if visible.Get() {
		t.Fatal("reactivation did not wait for a full delay")
	}
	app.Advance(time.Millisecond)
	if !visible.Get() {
		t.Fatal("reactivation never became visible")
	}
}
