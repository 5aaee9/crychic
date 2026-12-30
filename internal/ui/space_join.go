// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// joinSpaceChild joins a room or space listed in a space's hierarchy and stays
// where the user is. One that takes a knock or an invite opens its details,
// which offer that instead.
func (a *App) joinSpaceChild(cx *core.Scope, ch state.SpaceChildRoom, busy *core.Signal[bool]) {
	if a.matrix == nil || ch.ID == "" || busy.GetUntracked() {
		return
	}
	switch ch.JoinRule {
	case event.JoinRuleKnock, event.JoinRuleInvite, event.JoinRulePrivate:
		a.openUnjoinedRoom(cx, ch)
		return
	}
	svc := a.matrix
	busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, err := svc.JoinRoom(ctx, string(ch.ID), ch.Via)
		a.postToRoot(func(root *core.Scope) {
			if !cx.Disposed() {
				busy.Set(false)
			}
			if svc != a.matrix {
				return
			}
			switch {
			case err == nil:
				a.showToast(locales.ModalJoinedTarget(root, ch.Name))
			case ch.JoinRule == event.JoinRuleKnockRestricted && matrix.IsForbidden(err):
				a.showToast(locales.DetailsKnockNeeded(root, ch.Name))
				a.openUnjoinedRoom(root, ch)
			default:
				a.showErrorToast(err, formatMatrixError(locales.For(root), err))
			}
		})
	}()
}
