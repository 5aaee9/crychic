// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
)

func TestParsePaletteTargetReadsMatrixText(t *testing.T) {
	cases := []struct {
		text string
		want paletteTarget
	}{
		{"https://matrix.to/#/@bob:example.org", paletteTarget{user: "@bob:example.org"}},
		{"matrix.to/#/@bob:example.org", paletteTarget{user: "@bob:example.org"}},
		{"matrix:u/bob:example.org", paletteTarget{user: "@bob:example.org"}},
		{" @bob:example.org\n", paletteTarget{user: "@bob:example.org"}},
		{"#room:example.org", paletteTarget{room: "#room:example.org"}},
		{"https://matrix.to/#/!abc:example.org/$ev?via=example.org", paletteTarget{room: "!abc:example.org", event: "$ev", via: []string{"example.org"}}},
	}
	for _, c := range cases {
		got, ok := parsePaletteTarget(c.text)
		if !ok || got.user != c.want.user || got.room != c.want.room || got.event != c.want.event || len(got.via) != len(c.want.via) {
			t.Errorf("parsePaletteTarget(%q) = %+v, %v; want %+v", c.text, got, ok, c.want)
		}
	}
	for _, text := range []string{"https://example.org/#/@bob:example.org", "hello", "example.org"} {
		if got, ok := parsePaletteTarget(text); ok {
			t.Errorf("parsePaletteTarget(%q) = %+v, want no target", text, got)
		}
	}
}

func startScanQRTest(t *testing.T, scan func(nsgotest.CodeScan) (*core.ScannedCode, error)) (*App, *nsgotest.App) {
	t.Helper()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	app.SetEnvironment(core.Environment{ScanCode: true})
	app.ScanCode = scan
	app.Settle()
	app.RightClick("id:account-switcher-trigger")
	app.Settle()
	app.Press("text:Scan QR Code")
	app.Settle()
	return a, app
}

func TestScanQROpensScannedUser(t *testing.T) {
	a, app := startScanQRTest(t, func(nsgotest.CodeScan) (*core.ScannedCode, error) {
		return &core.ScannedCode{Kind: core.CodeQR, Text: "https://matrix.to/#/@bob:example.org"}, nil
	})
	if len(app.Scans) != 1 {
		t.Fatalf("scans = %d, want 1", len(app.Scans))
	}
	if got := a.userDetailsID.Get(); got != id.UserID("@bob:example.org") {
		t.Fatalf("userDetailsID = %q, want the scanned user", got)
	}
}

func TestScanQRShowsOtherText(t *testing.T) {
	const text = "WIFI:S:example;T:WPA;P:secret;;"
	a, app := startScanQRTest(t, func(nsgotest.CodeScan) (*core.ScannedCode, error) {
		return &core.ScannedCode{Kind: core.CodeQR, Text: text}, nil
	})
	requireTexts(t, app, "Not a Matrix Link", text)
	app.Press("id:scanned-text-copy")
	app.Settle()
	if got := app.Clipboard; got != text {
		t.Fatalf("clipboard = %q, want the scanned text", got)
	}
	app.Press("id:scanned-text-close")
	app.Settle()
	if a.hasModal("scanned-text") {
		t.Fatal("Close should close the scanned text")
	}
}

func TestScanQRFailureShowsToast(t *testing.T) {
	a, app := startScanQRTest(t, func(nsgotest.CodeScan) (*core.ScannedCode, error) {
		return nil, errors.New("camera: camera access denied")
	})
	requireTexts(t, app, "Could not use the camera")
	if a.hasModal("scanned-text") || a.userDetailsID.Get() != "" {
		t.Fatal("a failed scan should open nothing")
	}
}

func TestScanQRHiddenWithoutScanner(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
	app.RightClick("id:account-switcher-trigger")
	app.Settle()
	app.Find("text:Show QR Code")
	if app.Exists("text:Scan QR Code") {
		t.Fatal("Scan QR Code should be hidden where the device cannot scan")
	}
}
