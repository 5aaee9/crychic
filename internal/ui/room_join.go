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

	"crychic/internal/theme"
)

// A preview and its details dialog share one request and one draft reason.
type roomJoin struct {
	busy, knockOnly *core.Signal[bool]
	reason          *core.Signal[string]
}

func newRoomJoin(cx *core.Scope) *roomJoin {
	return &roomJoin{busy: core.NewSignal(cx, false), knockOnly: core.NewSignal(cx, false), reason: core.NewSignal(cx, "")}
}

func (j *roomJoin) knockMode(d *matrix.RoomDetails) bool {
	if d == nil || !d.Unjoined || d.Membership == event.MembershipJoin || d.Membership == event.MembershipInvite || d.Membership == event.MembershipKnock {
		return false
	}
	return d.JoinRule == event.JoinRuleKnock || d.JoinRule == event.JoinRuleKnockRestricted && j.knockOnly.Get()
}

func (a *App) roomJoinButton(cx *core.Scope, j *roomJoin, details func() *matrix.RoomDetails) core.Node {
	submit := func() { a.submitRoomJoin(j, details()) }
	return core.Show{
		When: func() bool { d := details(); return d != nil && d.Membership == event.MembershipKnock },
		Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: uiPt(10)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return locales.DetailsKnockSent(cx) }, Style: core.Style{FontSize: uiPt(13), Color: theme.ColorTextMuted}},
				a.adwCompactButtonBusy(cx, func() string { return locales.DetailsWithdrawKnock(cx) }, adwButtonRegular, nil, j.busy.Get, submit),
			}}
		},
		Else: func(cx *core.Scope) core.Node {
			return a.adwCompactButtonBusy(cx, func() string {
				if j.knockMode(details()) {
					return locales.DetailsRequestToJoin(cx)
				}
				return locales.ModalJoinButton(cx)
			}, adwButtonSuggested, nil, func() bool { d := details(); return j.busy.Get() || d != nil && d.Membership == event.MembershipJoin }, submit)
		},
	}
}

func (a *App) knockEntry(cx *core.Scope, j *roomJoin, details func() *matrix.RoomDetails) core.Node {
	return a.adwPreferencesGroupFunc(cx, nil, nil, a.adwEntryRowFunc(cx, func() string { return locales.DetailsKnockMessage(cx) }, func() string { return locales.DetailsKnockMessagePlaceholder(cx) }, j.reason, false, func() {
		if d := details(); j.knockMode(d) {
			a.submitRoomJoin(j, d)
		}
	}))
}

func (a *App) submitRoomJoin(j *roomJoin, d *matrix.RoomDetails) {
	if d == nil || !d.Unjoined || d.Membership == event.MembershipJoin || a.matrix == nil || j.busy.GetUntracked() {
		return
	}
	target := d.JoinTarget
	if target == "" {
		target = string(d.CanonicalAlias)
	}
	if target == "" {
		target = string(d.ID)
	}
	withdraw := d.Membership == event.MembershipKnock
	if target == "" || withdraw && d.ID == "" {
		return
	}
	name := d.Name
	if name == "" {
		name = target
	}
	knock, reason := j.knockMode(d), j.reason.GetUntracked()
	// Joining the unjoined sub-spaces above the room first keeps it listed
	// under them in the selected space.
	var parents []state.SpaceChildRoom
	if sid := a.selectedSpace.GetUntracked(); !withdraw && !knock && d.ID != "" && a.store != nil && sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs {
		parents = a.store.UnjoinedParentsWithin(sid, d.ID)
	}
	svc := a.matrix
	key := a.detailsRoom.GetUntracked()
	preview := a.previewRoom.GetUntracked()
	if preview != nil && preview.join == j {
		key = preview.key
	} else {
		preview = nil
	}
	j.busy.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		rid := d.ID
		var err error
		var failedParent string
		for _, p := range parents {
			if _, err = svc.JoinRoom(ctx, string(p.ID), p.Via); err != nil {
				failedParent = p.Name
				break
			}
		}
		switch {
		case err != nil:
		case withdraw:
			err = svc.WithdrawKnock(ctx, rid)
		case knock:
			rid, err = svc.KnockRoom(ctx, target, d.JoinVia, reason)
		default:
			rid, err = svc.JoinRoom(ctx, target, d.JoinVia)
		}
		a.postToRoot(func(cx *core.Scope) {
			if svc != a.matrix || (preview != nil && preview.ctx.Err() != nil) || (preview == nil && a.detailsRoom.GetUntracked() != key) {
				return
			}
			j.busy.Set(false)
			if failedParent != "" {
				a.showErrorToast(err, locales.DetailsJoinParentFailed(cx, failedParent, formatMatrixError(locales.For(cx), err)))
				return
			}
			if err != nil {
				if !withdraw && !knock && d.JoinRule == event.JoinRuleKnockRestricted && matrix.IsForbidden(err) {
					j.knockOnly.Set(true)
					a.showToast(locales.DetailsKnockNeeded(cx, name))
					return
				}
				msg := formatMatrixError(locales.For(cx), err)
				if withdraw {
					msg = locales.DetailsWithdrawKnockFailed(cx, msg)
				}
				a.showErrorToast(err, msg)
				return
			}
			switch {
			case withdraw:
				a.setUnjoinedMembership(key, rid, event.MembershipLeave)
				a.showToast(locales.DetailsKnockWithdrawn(cx, name))
			case knock:
				j.reason.Set("")
				a.setUnjoinedMembership(key, rid, event.MembershipKnock)
				a.showToast(locales.DetailsKnockSentToast(cx, name))
			default:
				if a.detailsRoom.GetUntracked() == key {
					a.detailsRoom.Set("")
				}
				if preview != nil {
					// /join can finish before sync supplies the first local timeline.
					a.setUnjoinedMembership(key, rid, event.MembershipJoin)
					a.syncUIOnStateChange()
				} else if d.IsSpace {
					a.navigateSpace(rid)
				} else {
					a.navigateRoom(rid)
				}
				a.showToast(locales.ModalJoinedTarget(cx, name))
			}
		})
	}()
}
