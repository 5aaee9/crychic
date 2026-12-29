// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// setPolicyServerFn and unsetPolicyServerFn reach the room's MSC4284
// policy server through the test hooks when set, else through matrix.
func (a *App) setPolicyServerFn() func(context.Context, id.RoomID, string) (matrix.RoomPolicyServer, error) {
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.setPolicyServer != nil {
		return a.roomSettingsHooks.setPolicyServer
	}
	if a.matrix != nil {
		return a.matrix.SetRoomPolicyServer
	}
	return nil
}

func (a *App) unsetPolicyServerFn() func(context.Context, id.RoomID) error {
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.unsetPolicyServer != nil {
		return a.roomSettingsHooks.unsetPolicyServer
	}
	if a.matrix != nil {
		return a.matrix.RemoveRoomPolicyServer
	}
	return nil
}

// formatPolicyServerError names why a server could not become the policy
// server; other errors pass through as the homeserver wrote them.
func formatPolicyServerError(msgs locales.Messages, server string, err error) string {
	switch {
	case errors.Is(err, matrix.ErrPolicyServerName):
		return msgs.PolicyServerInvalidName()
	case errors.Is(err, matrix.ErrPolicyServerNoKey):
		return msgs.PolicyServerNotFound(server)
	default:
		return msgs.PolicyServerSetFailed(formatMatrixError(msgs, err))
	}
}

// policyServerRow is the Access & Privacy row of the room's MSC4284 policy
// server, which checks every event sent to the room for spam. Members who
// may change it type a server name; the others see the server, when the
// room has one.
func (a *App) policyServerRow(cx *core.Scope, d *matrix.RoomDetails, canSet bool) core.Node {
	if d == nil || d.ID == "" {
		return nil
	}
	if !canSet {
		if d.PolicyServer == "" {
			return nil
		}
		server := d.PolicyServer
		return a.adwActionRowFunc(cx, func() string { return locales.DetailsPolicyServer(cx) }, func() string { return server }, nil, nil)
	}
	rid := d.ID
	saved := core.NewSignal(cx, d.PolicyServer)
	input := core.NewSignal(cx, d.PolicyServer)
	busy := core.NewSignal(cx, false)

	hasChanges := func() bool {
		return strings.TrimSpace(input.Get()) != saved.Get()
	}
	finish := func(server string) {
		saved.Set(server)
		input.Set(server)
		d.PolicyServer = server
	}
	remove := func() {
		removeFn := a.unsetPolicyServerFn()
		if saved.Get() == "" || removeFn == nil {
			return
		}
		runScopedOp(cx, scopedOpOptions{
			Busy:  busy,
			Guard: a.sameMatrix(a.matrix),
			Work: func(ctx context.Context) error {
				return removeFn(ctx, rid)
			},
			OnDone: func(err error) {
				if err != nil {
					a.showErrorToast(err, locales.PolicyServerRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				finish("")
				a.showToast(locales.PolicyServerRemoved(cx))
			},
		})
	}
	save := func() {
		if !hasChanges() {
			return
		}
		server := strings.TrimSpace(input.Get())
		if server == "" {
			remove()
			return
		}
		setFn := a.setPolicyServerFn()
		if setFn == nil {
			return
		}
		runScopedOpResult(cx, scopedOpResultOptions[matrix.RoomPolicyServer]{
			Busy:  busy,
			Guard: a.sameMatrix(a.matrix),
			Work: func(ctx context.Context) (matrix.RoomPolicyServer, error) {
				return setFn(ctx, rid, server)
			},
			OnDone: func(policy matrix.RoomPolicyServer, err error) {
				if err != nil {
					a.showErrorToast(err, formatPolicyServerError(locales.For(cx), server, err))
					return
				}
				finish(policy.Server)
				a.showToast(locales.PolicyServerSet(cx, policy.Server))
			},
		})
	}

	// One fixed slot holds the spinner, the save button or the remove
	// button, so the field never moves.
	suffix := core.View{
		Style: core.Style{
			Width:          core.Pt(uiPt(32)),
			Height:         core.Pt(uiPt(32)),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			FlexShrink:     core.NoShrink,
		},
		Children: []core.Node{
			core.Show{
				When: busy.Get,
				Then: func(cx *core.Scope) core.Node {
					return nsui.Spinner{Size: uiPt(15), LineWidth: uiPt(2), Tint: func() core.Color { return a.roles().Accent }}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: hasChanges,
						Then: func(cx *core.Scope) core.Node {
							return withTestID(a.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.DetailsSaveChanges(cx) }, nil, save), "policy-server-save")
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return saved.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return withTestID(a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.PolicyServerTurnOff(cx) }, nil, remove), "policy-server-remove")
								},
							}
						},
					}
				},
			},
		},
	}
	return a.adwEntryRowWithSuffixFunc(
		cx,
		func() string { return locales.DetailsPolicyServer(cx) },
		func() string { return locales.PolicyServerPlaceholder(cx) },
		input, false, save, suffix,
	)
}
