// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// shareQR is what the share QR code dialog shows: a matrix.to link and the
// name, Matrix ID and avatar of the user or room it leads to.
type shareQR struct {
	Name   string
	ID     string
	Link   string
	Avatar shareQRAvatar
}

type shareQRAvatar struct {
	MXC        id.ContentURIString
	Abbr       string
	ColorIndex int
}

func newShareQR(matrixID, name, link string, avatar shareQRAvatar) *shareQR {
	if matrixID == "" {
		return nil
	}
	if name == "" {
		name = matrixID
	}
	return &shareQR{Name: name, ID: matrixID, Link: link, Avatar: avatar}
}

func userShareQR(uid id.UserID, name string, avatar shareQRAvatar) *shareQR {
	return newShareQR(string(uid), name, uid.URI().MatrixToURL(), avatar)
}

func aliasShareQR(alias id.RoomAlias, name string, avatar shareQRAvatar) *shareQR {
	return newShareQR(string(alias), name, alias.URI().MatrixToURL(), avatar)
}

func (a *App) roomShareQR(roomID id.RoomID, name string, avatar shareQRAvatar) *shareQR {
	return newShareQR(string(roomID), name, a.matrix.RoomLink(roomID), avatar)
}

// ownShareQR is the share QR code for the signed-in account.
func (a *App) ownShareQR() *shareQR {
	return readAccount(a, func(st *state.Store) *shareQR {
		me := st.Account.DisplayAccount()
		return userShareQR(me.UserID(), me.DisplayName(), shareQRAvatar{MXC: me.Avatar(), Abbr: me.Abbr(), ColorIndex: me.ColorIndex()})
	})
}

// showShareQR opens the share QR code dialog for target.
func (a *App) showShareQR(initial *shareQR) {
	if initial == nil || initial.Link == "" {
		return
	}
	presentPopup(a, "share-qr", initial, func(cx *core.Scope, target func() *shareQR, _ func()) adwPopupSpec {
		return adwPopupSpec{
			TitleFunc: func() string {
				if t := target(); t != nil {
					return t.Name
				}
				return ""
			},
			Width: uiPt(320),
			Body: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					t := target()
					if t == nil {
						return core.Group{}
					}
					label := func() string { return locales.ShareQRLabel(cx, t.Name) }
					children := []core.Node{a.qrCodeView(cx, []byte(t.Link), label, uiPt(280), &t.Avatar)}
					if t.ID != t.Name {
						handle := a.adwMatrixIDHandle(t.ID)
						handle.TestID = "share-qr-id"
						handle.MaxLines = 0
						handle.Style.TextAlign = core.TextAlignCenter
						children = append(children, handle)
					}
					children = append(children, withTestID(a.adwPillButton(cx, func() string {
						return locales.MsgCopyLink(cx)
					}, adwButtonSuggested, func() {
						cx.SetClipboard(t.Link)
						a.showToast(locales.MsgCopiedLink(cx))
					}), "share-qr-copy"))
					return core.View{
						TestID:   "share-qr-code",
						Style:    core.Style{Padding: edgesXY(uiPt(16), uiPt(20)), Gap: uiPt(14), AlignItems: core.AlignCenter},
						Children: children,
					}
				}),
			},
		}
	})
}

// shareQRButton is the icon button beside a user ID or room address that
// opens its share QR code.
func (a *App) shareQRButton(cx *core.Scope, target func() *shareQR) core.Node {
	return a.adwIconButtonFunc(cx, lucide.QrCode, func() string { return locales.ShareQRShow(cx) }, nil, func() {
		a.showShareQR(target())
	})
}
