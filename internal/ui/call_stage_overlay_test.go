// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/state"
)

func newScreenStage(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	a, app := newCallTestApp(t, nil)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID: "!call:example.org", Phase: state.CallConnected, LocalMemberID: "alice",
			StartedAt: time.Now(), Capabilities: state.CallCapabilities{Audio: true, Video: true, ScreenShare: true},
			Streams: []state.CallStream{{ID: "share", MemberID: "alice", Kind: state.CallStreamScreen}},
		})
	})
	app.Settle()
	return a, app
}

func TestCallStageOverlayPosition(t *testing.T) {
	_, app := newScreenStage(t)
	const bar = "id:call-stage-controls"
	surface := app.Find("id:call-stream-surface-share")
	before := surface.WindowFrame()
	controls := app.Find(bar).WindowFrame()
	strip := app.Find("id:call-stage-filmstrip").WindowFrame()
	if controls.Origin.Y < before.Origin.Y || controls.Origin.Y+controls.Size.Height > before.Origin.Y+before.Size.Height || controls.Origin.Y+controls.Size.Height > strip.Origin.Y {
		t.Fatalf("controls %v should overlay the spotlight %v above the filmstrip %v", controls, before, strip)
	}
}

func TestCallStageOverlayFitsShortestStage(t *testing.T) {
	a, app := newScreenStage(t)
	surface := app.Find("id:call-stream-surface-share")
	app.Post(func() { a.setCallStageHeight(a.rootCx, 0) })
	app.Settle()
	bar := app.Find("id:call-stage-controls").WindowFrame()
	share := app.Find("id:call-stream-surface-share").WindowFrame()
	if bar.Origin.Y < share.Origin.Y || bar.Origin.Y+bar.Size.Height > share.Origin.Y+share.Size.Height {
		t.Fatalf("controls %v extend outside the shared screen %v", bar, share)
	}
	if share.Size.Height < uiPt(callMinTileH) || app.Exists("id:call-stage-filmstrip") {
		t.Fatalf("insufficient room for the shared screen: %v", share)
	}
	app.Post(a.resetCallStageHeight)
	app.Settle()
	if !app.Exists("id:call-stage-filmstrip") || app.Find("id:call-stream-surface-share") != surface {
		t.Fatal("resizing should restore the filmstrip without restarting the shared screen")
	}
}
