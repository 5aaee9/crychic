// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/netfault"
)

func TestDeveloperSimulationControls(t *testing.T) {
	t.Cleanup(func() { netfault.Set(netfault.Config{}) })
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("development")
	app.Settle()
	if app.Exists("text:Simulating network faults") {
		t.Fatal("simulation banner shown with no simulation")
	}

	app.Press(`text:"Simulate Poor Connection"`)
	app.Settle()
	app.Press(`role:menu >> label:"Slow (3G)"`)
	app.Settle()
	if got := netfault.Get(); got.Connection != netfault.ConnectionSlow || got.Server != netfault.ServerOff {
		t.Fatalf("simulation after choosing slow = %+v", got)
	}
	if got := a.netFault.Get(); got.Connection != netfault.ConnectionSlow {
		t.Fatalf("app simulation = %+v", got)
	}
	app.Find("text:Simulating network faults")

	app.Press(`text:"Simulate Poor Server"`)
	app.Settle()
	app.Press(`role:menu >> label:"Rate limited (429)"`)
	app.Settle()
	if got := netfault.Get(); got.Server != netfault.ServerRateLimited {
		t.Fatalf("simulation after choosing rate limited = %+v", got)
	}

	app.Press(`text:"Simulate Poor Server"`)
	app.Settle()
	app.Press(`role:menu >> label:Off`)
	app.Settle()
	if got := netfault.Get(); got.Server != netfault.ServerOff || got.Connection != netfault.ConnectionSlow {
		t.Fatalf("simulation after turning the server fault off = %+v", got)
	}

	app.Press(`text:"Simulate Poor Connection"`)
	app.Settle()
	app.Press(`role:menu >> label:Off`)
	app.Settle()
	if !netfault.Get().Off() {
		t.Fatalf("simulation still active: %+v", netfault.Get())
	}
	if app.Exists("text:Simulating network faults") {
		t.Fatal("simulation banner still shown after turning the simulation off")
	}
}
