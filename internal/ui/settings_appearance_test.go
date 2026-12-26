// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func TestSearchServerFromInputAcceptsAddresses(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"matrix.org", "matrix.org", true},
		{"  Matrix.ORG ", "matrix.org", true},
		{"matrix.org/", "matrix.org", true},
		{"https://matrix.org", "matrix.org", true},
		{"https://matrix.org/", "matrix.org", true},
		{"HTTPS://Matrix.org/", "matrix.org", true},
		{"https://matrix.org:443/", "matrix.org", true},
		{"http://example.org:80", "example.org", true},
		{"https://example.org:8448", "example.org:8448", true},
		{"https://[::1]:8448/", "[::1]:8448", true},
		{"example.org:8448", "example.org:8448", true},
		{"", "", false},
		{"https://", "", false},
		{"https://matrix.org/_matrix/client", "", false},
		{"https://matrix.org/?q=1", "", false},
		{"https://matrix.org/#/room", "", false},
		{"https://user@matrix.org", "", false},
		{"ftp://matrix.org", "", false},
		{"matrix.org/path", "", false},
		{"bad host", "", false},
	}
	for _, tc := range cases {
		got, ok := searchServerFromInput(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("searchServerFromInput(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// Without a hardware keyboard the send options name what sends instead of
// key chords the on-screen keyboard cannot type.
func TestSendKeyOptionsWithoutHardwareKeyboard(t *testing.T) {
	prefsStore := config.NewPrefsStore(nil, config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefsStore, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(480, 900), nsgotest.Environment(mobileTestEnv()))
	a.openSettingsTab("general")
	app.Settle()
	if app.Exists("text:Shift+Enter") {
		t.Fatal("Shift+Enter offered without a hardware keyboard")
	}
	if app.Exists("text:Ctrl+Enter") {
		t.Fatal("Ctrl+Enter offered without a hardware keyboard")
	}
	app.Find(`text:"Keyboard"`)
	app.Press(`text:"Send button"`)
	app.Settle()
	if got := prefsStore.Get().SendKey; got != config.SendKeyShiftEnter {
		t.Fatalf("SendKey = %q, want %q", got, config.SendKeyShiftEnter)
	}
}
