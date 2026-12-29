// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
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
	presentPopup(a, "device-sign-out", deviceIDs, func(cx *core.Scope, currentIDs func() []id.DeviceID, dismiss func()) adwPopupSpec {
		d := a.ownDevices
		busy := core.NewSignal(cx, false)
		errText := core.NewSignal(cx, "")
		uia := newUIAPrompt(cx)

		closeDialog := func() {
			if busy.Get() {
				return
			}
			dismiss()
		}

		confirm := func() {
			ids := currentIDs()
			if busy.Get() || len(ids) == 0 {
				return
			}
			auth, ok := uia.auth()
			if !ok {
				return
			}
			busy.Set(true)
			errText.Set("")
			svc := a.matrix
			go func() {
				err := a.deleteOwnDevices(context.Background(), svc, ids, auth)
				cx.Post(func() {
					busy.Set(false)
					switch {
					case uia.handle(cx, err, errText):
					case err != nil:
						errText.Set(a.inlineMatrixError(locales.For(cx), err))
					default:
						dismiss()
						a.dismissModal("device-details")
						a.showToast(locales.DeviceSignedOut(cx, len(ids)))
						a.refreshOwnDevices(cx)
					}
				})
			}()
		}

		prompt := func() string {
			ids := currentIDs()
			if len(ids) == 1 {
				if dev, ok := d.ownDevice(ids[0]); ok {
					return locales.DeviceSignOutConfirmOne(cx, dev.DisplayName)
				}
			}
			return locales.DeviceSignOutConfirmMany(cx, len(ids))
		}

		return adwPopupSpec{
			OnOpenChange: func(open bool, _ base.Reason) {
				if !open {
					closeDialog()
				}
			},
			TitleFunc: func() string { return locales.DeviceSignOutTitle(cx) },
			Width:     uiPt(400),
			Body: []core.Node{
				core.View{
					Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(10)},
					Children: []core.Node{
						core.Text{
							ContentFunc: prompt,
							Style:       core.Style{FontSize: uiPt(13.5), Color: theme.ColorText},
						},
						a.uiaPromptView(cx, uia, nil, confirm),
						a.inlineError(errText),
					},
				},
			},
			Footer: []core.Node{
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
				withTestID(a.adwCompactButtonBusy(cx, func() string {
					if uia.usesBrowser() {
						return locales.CommonContinue(cx)
					}
					return locales.DeviceSignOut(cx)
				}, adwButtonDestructive, nil, busy.Get, confirm), "device-sign-out-confirm"),
			},
		}
	})
}
