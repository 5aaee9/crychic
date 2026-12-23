// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// shareQR is what the share QR code dialog shows: a matrix.to link and the
// name of the user or room it leads to.
type shareQR struct {
	Name string
	Link string
}

// userShareQR is the share QR code for uid, shown under name.
func userShareQR(uid id.UserID, name string) *shareQR {
	if uid == "" {
		return nil
	}
	if name == "" {
		name = string(uid)
	}
	return &shareQR{Name: name, Link: uid.URI().MatrixToURL()}
}

// aliasShareQR is the share QR code for the room address alias.
func aliasShareQR(alias id.RoomAlias, name string) *shareQR {
	if alias == "" {
		return nil
	}
	if name == "" {
		name = string(alias)
	}
	return &shareQR{Name: name, Link: alias.URI().MatrixToURL()}
}

// roomShareQR is the share QR code for roomID, with servers that can route a
// join in its link.
func (a *App) roomShareQR(roomID id.RoomID, name string) *shareQR {
	if roomID == "" {
		return nil
	}
	if name == "" {
		name = string(roomID)
	}
	return &shareQR{Name: name, Link: a.matrix.RoomLink(roomID)}
}

// ownShareQR is the share QR code for the signed-in account.
func (a *App) ownShareQR() *shareQR {
	if a.store == nil {
		return nil
	}
	var uid id.UserID
	var name string
	a.store.WithRLock(func(st *state.Store) {
		uid, name = st.Account.UserID, st.Account.DisplayName
	})
	return userShareQR(uid, name)
}

// showShareQR opens the share QR code dialog for target.
func (a *App) showShareQR(target *shareQR) {
	if target == nil || target.Link == "" {
		return
	}
	a.shareQRTarget.Set(target)
}

// shareQRButton is the icon button beside a user ID or room address that
// opens its share QR code.
func (a *App) shareQRButton(cx *core.Scope, target func() *shareQR) core.Node {
	return a.adwIconButtonFunc(cx, lucide.QrCode, func() string { return locales.ShareQRShow(cx) }, nil, func() {
		a.showShareQR(target())
	})
}

// shareQRDialog shows a matrix.to link as a QR code, so another device can
// scan it to open the user or room.
func (a *App) shareQRDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.shareQRTarget.Set(nil) }
	link := func() string {
		if t := a.shareQRTarget.Get(); t != nil {
			return t.Link
		}
		return ""
	}
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.shareQRTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string {
			if t := a.shareQRTarget.Get(); t != nil {
				return t.Name
			}
			return ""
		},
		Width: uiPt(360),
		Body: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				t := a.shareQRTarget.Get()
				if t == nil {
					return core.Group{}
				}
				name := t.Name
				return withTestID(core.View{
					Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12), AlignItems: core.AlignCenter},
					Children: []core.Node{
						a.qrCodeView(cx, []byte(t.Link), func() string { return locales.ShareQRLabel(cx, name) }, uiPt(240)),
						core.Text{
							TestID:     "share-qr-link",
							Content:    t.Link,
							Selectable: core.SelectableOn,
							StyleFunc: func() core.Style {
								return core.Style{
									FontFamily: a.effectiveMonoFontFamily(),
									FontSize:   uiPt(12.5),
									Color:      a.roles().TextSecondary,
									TextAlign:  core.TextAlignCenter,
								}
							},
						},
					},
				}, "share-qr-code")
			}),
		},
		Footer: []core.Node{
			withTestID(a.adwCompactButton(cx, func() string { return locales.MsgCopyLink(cx) }, adwButtonRegular, func() {
				if l := link(); l != "" {
					cx.SetClipboard(l)
					a.showToast(locales.MsgCopiedLink(cx))
				}
			}), "share-qr-copy"),
			withTestID(a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, closeDialog), "share-qr-close"),
		},
	})
}
