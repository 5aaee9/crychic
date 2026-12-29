// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/nfcverify"
	"crychic/internal/state"
)

func TestNFCTapHiddenWithoutHardware(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	app.RightClick("id:account-switcher-trigger")
	app.Settle()
	app.Find("text:Show QR Code")
	if app.Exists("text:Make friend with a tap") {
		t.Fatal("Make friend with a tap should be hidden where NFC is not supported")
	}
}

func TestNFCTapOpensDialogAndUserCard(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	a.nfcSupportedOverride = func(*core.Scope) bool { return true }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 760), nsgotest.Environment(core.Environment{
		OS:    core.OSAndroid,
		Idiom: core.IdiomPhone,
	}))
	app.RightClick("id:account-switcher-trigger")
	app.Settle()
	app.Press("text:Make friend with a tap")
	app.Settle()

	app.Find("id:nfc-tap-dialog")
	app.Find("id:nfc-tap-icon")
	app.Find("id:nfc-tap-identity")
	app.Find("id:nfc-tap-prompt")

	// Simulate a successful mutual NFC tap with @bob:example.org.
	app.Post(func() {
		a.handleNFCTapResult(a.rootCx, nfcverify.ExchangeResult{
			Role: nfcverify.RoleReader,
			Peer: nfcverify.CardPayload{
				UserID:   "@bob:example.org",
				DeviceID: "BOBDEV1",
			},
		})
	})
	app.Settle()

	if a.hasModal("nfc-tap") {
		t.Fatal("nfc-tap modal should close after a successful tap")
	}
	if got := a.userDetailsID.Get(); got != id.UserID("@bob:example.org") {
		t.Fatalf("userDetailsID = %q, want @bob:example.org", got)
	}
}

func TestNFCTapSameAccountShowsToastWithoutOpeningCard(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), st)
	a.nfcSupportedOverride = func(*core.Scope) bool { return true }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 760))
	a.openNFCTap()
	app.Settle()

	var myUID string
	st.WithRLock(func(s *state.Store) { myUID = string(s.Account.UserID) })
	app.Post(func() {
		a.handleNFCTapResult(a.rootCx, nfcverify.ExchangeResult{
			Role: nfcverify.RoleHCE,
			Peer: nfcverify.CardPayload{
				UserID:   myUID,
				DeviceID: "OTHERDEV",
			},
		})
	})
	app.Settle()

	if a.hasModal("nfc-tap") {
		t.Fatal("nfc-tap modal should close after tapping same account")
	}
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("userDetailsID = %q, want empty on same-account tap", got)
	}
	requireTexts(t, app, "That phone is signed in to the same account.")
}
