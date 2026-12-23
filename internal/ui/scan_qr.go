// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// verificationQRPrefix starts the QR code a device shows to be verified.
const verificationQRPrefix = "MATRIX"

// scanQR reads a QR code with the camera and opens the user or room it names,
// or verifies the device that shows it.
func (a *App) scanQR(cx *core.Scope) {
	cx.ScanCode(core.ScanOptions{}, func(code *core.ScannedCode, err error) {
		switch {
		case err != nil:
			a.showToast(locales.CallCameraFailed(cx))
		case code == nil:
		case bytes.HasPrefix(code.Bytes, []byte(verificationQRPrefix)):
			a.verifyScannedCode(cx, code.Bytes)
		default:
			a.openScannedText(cx, code.Text)
		}
	})
}

// scanVerificationCode reads the QR code another device shows to be verified
// and passes its bytes to verify.
func (a *App) scanVerificationCode(cx *core.Scope, verify func(data []byte)) {
	cx.ScanCode(core.ScanOptions{}, func(code *core.ScannedCode, err error) {
		switch {
		case err != nil:
			a.showToast(locales.CallCameraFailed(cx))
		case code != nil:
			verify(code.Bytes)
		}
	})
}

// verifyScannedCode verifies the device whose QR code data is, in the
// verification in progress.
func (a *App) verifyScannedCode(cx *core.Scope, data []byte) {
	svc := a.matrix
	if svc == nil {
		return
	}
	go func() {
		if err := svc.Trust().ScanQRCode(context.Background(), data); err != nil {
			cx.Post(func() { a.showToast(a.inlineMatrixError(locales.For(cx), err)) })
		}
	}()
}

// openScannedText opens the user, room or message that text names, the way
// global search reads a typed address, and shows text it cannot read as one.
func (a *App) openScannedText(cx *core.Scope, text string) {
	target, ok := parsePaletteTarget(text)
	switch {
	case !ok:
		a.scannedText.Set(text)
	case target.user != "":
		a.openUserDetails(cx, target.user, "")
	default:
		a.openRoomTarget(cx, target.room, target.event, target.via)
	}
}

// scannedTextDialog shows a scanned code that names no Matrix user or room,
// for the user to read or copy.
func (a *App) scannedTextDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.scannedText.Set("") }
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.scannedText.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ScanQRNotMatrix(cx) },
		Width:     uiPt(360),
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{MaxHeight: core.Pt(uiPt(240)), Padding: core.All(uiPt(16))},
				Children: []core.Node{
					core.Text{
						TestID:      "scanned-text",
						ContentFunc: a.scannedText.Get,
						Selectable:  core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{
								FontFamily: a.effectiveMonoFontFamily(),
								FontSize:   uiPt(12.5),
								Color:      a.roles().Text,
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			withTestID(a.adwCompactButton(cx, func() string { return locales.MsgCopyText(cx) }, adwButtonRegular, func() {
				if text := a.scannedText.Get(); text != "" {
					cx.SetClipboard(text)
					a.showToast(locales.MsgCopied(cx))
				}
			}), "scanned-text-copy"),
			withTestID(a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closeDialog), "scanned-text-close"),
		},
	})
}
