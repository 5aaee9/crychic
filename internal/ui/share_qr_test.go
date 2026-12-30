// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

func TestShareQRLinks(t *testing.T) {
	if got := userShareQR("@bob:example.org", "", shareQRAvatar{}); got == nil || got.Link != "https://matrix.to/#/@bob:example.org" || got.Name != "@bob:example.org" {
		t.Fatalf("userShareQR = %+v", got)
	}
	if got := userShareQR("@bob:example.org", "Bob", shareQRAvatar{}); got == nil || got.Name != "Bob" {
		t.Fatalf("userShareQR with name = %+v", got)
	}
	if got := aliasShareQR("#room:example.org", "Room", shareQRAvatar{}); got == nil || got.Link != "https://matrix.to/#/%23room:example.org" || got.Name != "Room" {
		t.Fatalf("aliasShareQR = %+v", got)
	}
	if userShareQR("", "Bob", shareQRAvatar{}) != nil || aliasShareQR("", "Room", shareQRAvatar{}) != nil {
		t.Fatal("an empty ID has no share QR code")
	}
}

func TestUserDetailsOpensShareQR(t *testing.T) {
	const uid = "@bob:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	const avatar = "mxc://example.org/bob"
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", AvatarMXC: avatar, Abbr: "B", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	app.Press(`role:dialog >> label:"Show QR Code"`)
	app.Settle()
	if !a.hasModal("share-qr") {
		t.Fatal("share QR modal did not open")
	}
	requireTexts(t, app, "Bob", "Copy Link")
	if !app.Exists("id:share-qr-id") || slices.Contains(app.Texts(), "https://matrix.to/#/"+uid) {
		t.Fatal("the card should show the Matrix ID in place of the URL")
	}
	if !app.Exists(`label:"QR code for Bob"`) {
		t.Fatal("the code should be labeled with whom it leads to")
	}

	app.Press("id:share-qr-copy")
	app.Settle()
	if app.Clipboard != "https://matrix.to/#/"+uid {
		t.Fatalf("copied %q", app.Clipboard)
	}
	app.Key("escape")
	app.Settle()
	if a.hasModal("share-qr") {
		t.Fatal("Escape should close the share QR code")
	}
	if a.userDetailsID.Get() != uid {
		t.Fatal("closing the code should leave the profile open")
	}
}

func TestShareQRRoomLink(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(320, 640))
	const link = "https://matrix.to/#/%21room?via=example.org&via=matrix.org"
	a.showShareQR(newShareQR("!room", "", link, shareQRAvatar{}))
	app.Settle()
	requireTexts(t, app, "!room", "Copy Link")
	if app.Exists("id:share-qr-id") || slices.Contains(app.Texts(), link) {
		t.Fatal("a room ID used as the title should not be repeated below the code")
	}
	app.Press("id:share-qr-copy")
	app.Settle()
	if app.Clipboard != link {
		t.Fatalf("copied %q, want the full routing link", app.Clipboard)
	}
	app.Press(`role:dialog >> label:"Close"`)
	app.Settle()
	if a.hasModal("share-qr") {
		t.Fatal("the header close button should dismiss the share code")
	}
}
