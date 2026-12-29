// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/theme"
)

// openDeviceSignOutDialog confirms signing devices out through the client-server
// API, asking for the password or a browser step when the server wants one.
func (a *App) openDeviceSignOutDialog(deviceIDs []id.DeviceID) {
	if len(deviceIDs) == 0 {
		return
	}
	presentActionPopup(a, "device-sign-out", deviceIDs, func(ctl *actionPopupCtl[[]id.DeviceID]) actionPopupSpec {
		cx := ctl.Cx
		d := a.ownDevices
		uia := newUIAPrompt(cx)

		prompt := func() string {
			ids := ctl.Target()
			if len(ids) == 1 {
				if dev, ok := d.ownDevice(ids[0]); ok {
					return locales.DeviceSignOutConfirmOne(cx, dev.DisplayName)
				}
			}
			return locales.DeviceSignOutConfirmMany(cx, len(ids))
		}

		return actionPopupSpec{
			Title: func() string { return locales.DeviceSignOutTitle(cx) },
			Body: []core.Node{
				core.Text{ContentFunc: prompt, Style: core.Style{FontSize: uiPt(13.5), Color: theme.ColorText}},
				a.uiaPromptView(cx, uia, nil, ctl.Submit),
			},
			ConfirmLabel: func() string {
				if uia.usesBrowser() {
					return locales.CommonContinue(cx)
				}
				return locales.DeviceSignOut(cx)
			},
			ConfirmStyle:  adwButtonDestructive,
			ConfirmTestID: "device-sign-out-confirm",
			Prepare: func() (func(context.Context) error, func()) {
				ids := ctl.Target()
				auth, ok := uia.auth()
				if len(ids) == 0 || !ok {
					return nil, nil
				}
				svc := a.matrix
				return func(ctx context.Context) error {
						return a.deleteOwnDevices(ctx, svc, ids, auth)
					}, func() {
						a.dismissModal("device-details")
						a.showToast(locales.DeviceSignedOut(cx, len(ids)))
						a.refreshOwnDevices(cx)
					}
			},
			OnError: func(err error) bool { return uia.handle(cx, err, ctl.ErrText) },
		}
	})
}
