// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

func TestShareQRLinks(t *testing.T) {
	if got := userShareQR("@bob:example.org", ""); got == nil || got.Link != "https://matrix.to/#/@bob:example.org" || got.Name != "@bob:example.org" {
		t.Fatalf("userShareQR = %+v", got)
	}
	if got := userShareQR("@bob:example.org", "Bob"); got == nil || got.Name != "Bob" {
		t.Fatalf("userShareQR with name = %+v", got)
	}
	if got := aliasShareQR("#room:example.org", "Room"); got == nil || got.Link != "https://matrix.to/#/%23room:example.org" || got.Name != "Room" {
		t.Fatalf("aliasShareQR = %+v", got)
	}
	if userShareQR("", "Bob") != nil || aliasShareQR("", "Room") != nil {
		t.Fatal("an empty ID has no share QR code")
	}
}

func TestUserDetailsOpensShareQR(t *testing.T) {
	const uid = "@bob:example.org"
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", InRoom: true})
	a.userDetailsID.Set(uid)
	app.Advance(0)

	app.Press(`role:dialog >> label:"Show QR Code"`)
	app.Settle()
	got := a.shareQRTarget.Get()
	if got == nil || got.Name != "Bob" || got.Link != "https://matrix.to/#/"+uid {
		t.Fatalf("share QR target = %+v", got)
	}
	requireTexts(t, app, "https://matrix.to/#/"+uid, "Copy Link")
	if !app.Exists(`label:"QR code for Bob"`) {
		t.Fatal("the code should be labeled with whom it leads to")
	}

	app.Press("id:share-qr-close")
	app.Settle()
	if a.shareQRTarget.Get() != nil {
		t.Fatal("Close should close the share QR code")
	}
	if a.userDetailsID.Get() != uid {
		t.Fatal("closing the code should leave the profile open")
	}
}
