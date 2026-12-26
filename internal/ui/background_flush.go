// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// watchBackgroundFlush persists debounced local state whenever the app moves
// to the background, because mobile systems may kill a backgrounded process
// without running exit handlers.
func (a *App) watchBackgroundFlush(cx *core.Scope) {
	var wasBackground bool
	cx.Effect(func() {
		background := cx.Env().Lifecycle() == core.LifecycleBackground
		cx.Untrack(func() {
			if !background || wasBackground {
				wasBackground = background
				return
			}
			wasBackground = true
			a.flushOnBackground()
		})
	})
}

func (a *App) flushOnBackground() {
	if !a.IsStartupDowngraded() && a.chatView != nil {
		a.SnapshotActiveAnchor()
	}
	accounts := a.accounts
	svc := a.matrix
	prefs := a.prefsStore
	accPrefs := a.accountPrefsStore
	go func() {
		if accounts != nil {
			accounts.FlushPending()
		} else {
			if svc != nil {
				svc.FlushReadPositions()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = svc.FlushRecentEmoji(ctx)
				cancel()
			}
			if accPrefs != nil {
				accPrefs.Flush()
			}
		}
		if prefs != nil {
			prefs.Flush()
		}
	}()
}
