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
// name and avatar of the user or room it leads to.
type shareQR struct {
	Name   string
	Link   string
	Avatar shareQRAvatar
}

// shareQRAvatar is the avatar in the middle of a share QR code. A target with
// no avatar MXC gets a plain code.
type shareQRAvatar struct {
	MXC        id.ContentURIString
	Abbr       string
	ColorIndex int
}

// userShareQR is the share QR code for uid, shown under name.
func userShareQR(uid id.UserID, name string, avatar shareQRAvatar) *shareQR {
	if uid == "" {
		return nil
	}
	if name == "" {
		name = string(uid)
	}
	return &shareQR{Name: name, Link: uid.URI().MatrixToURL(), Avatar: avatar}
}

// aliasShareQR is the share QR code for the room address alias.
func aliasShareQR(alias id.RoomAlias, name string, avatar shareQRAvatar) *shareQR {
	if alias == "" {
		return nil
	}
	if name == "" {
		name = string(alias)
	}
	return &shareQR{Name: name, Link: alias.URI().MatrixToURL(), Avatar: avatar}
}

// roomShareQR is the share QR code for roomID, with servers that can route a
// join in its link.
func (a *App) roomShareQR(roomID id.RoomID, name string, avatar shareQRAvatar) *shareQR {
	if roomID == "" {
		return nil
	}
	if name == "" {
		name = string(roomID)
	}
	return &shareQR{Name: name, Link: a.matrix.RoomLink(roomID), Avatar: avatar}
}

// ownShareQR is the share QR code for the signed-in account.
func (a *App) ownShareQR() *shareQR {
	if a.store == nil {
		return nil
	}
	var target *shareQR
	a.store.WithRLock(func(st *state.Store) {
		me := st.Account.DisplayAccount()
		target = userShareQR(me.UserID(), me.DisplayName(), shareQRAvatar{MXC: me.Avatar(), Abbr: me.Abbr(), ColorIndex: me.ColorIndex()})
	})
	return target
}

// showShareQR opens the share QR code dialog for target.
func (a *App) showShareQR(initial *shareQR) {
	if initial == nil || initial.Link == "" {
		return
	}
	presentPopup(a, "share-qr", initial, func(cx *core.Scope, target func() *shareQR, dismiss func()) adwPopupSpec {
		return adwPopupSpec{
			TitleFunc: func() string {
				if t := target(); t != nil {
					return t.Name
				}
				return ""
			},
			Width: uiPt(360),
			Body: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					t := target()
					if t == nil {
						return core.Group{}
					}
					name := t.Name
					var avatar func(core.Points) core.Node
					if av := t.Avatar; av.MXC != "" {
						avatar = func(size core.Points) core.Node {
							return a.adwAvatar(cx,
								func() id.ContentURIString { return av.MXC },
								func() string { return av.Abbr },
								func() int { return av.ColorIndex },
								size, uiPt(999), size*2/5,
							)
						}
					}
					return withTestID(core.View{
						Style: core.Style{Padding: core.All(uiPt(16)), Gap: uiPt(12), AlignItems: core.AlignCenter},
						Children: []core.Node{
							a.qrCodeView(cx, []byte(t.Link), func() string { return locales.ShareQRLabel(cx, name) }, uiPt(240), avatar),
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
					if t := target(); t != nil && t.Link != "" {
						cx.SetClipboard(t.Link)
						a.showToast(locales.MsgCopiedLink(cx))
					}
				}), "share-qr-copy"),
				withTestID(a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, dismiss), "share-qr-close"),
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
