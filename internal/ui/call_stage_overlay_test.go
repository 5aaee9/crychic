// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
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

func TestCallStageOverlayTouchToggle(t *testing.T) {
	a, app := newScreenStage(t)
	const bar = "id:call-stage-controls"
	const tile = "id:call-tile-stream:share"
	surface := app.Find("id:call-stream-surface-share")
	before := surface.WindowFrame()
	app.Advance(videoControlsHideDelay)
	app.Advance(motionNormal)
	if len(app.QueryMounted(bar)) != 0 {
		t.Fatal("idle controls still mounted")
	}
	at := core.Point{X: 40, Y: 32}
	finger := app.Touch(tile, at)
	finger.Move(core.Point{X: 100, Y: 32})
	finger.Lift()
	if app.Exists(bar) || a.callPinnedTile.GetUntracked() != "" {
		t.Fatal("drag was treated as a tap")
	}
	app.Touch(tile, at).Lift()
	app.Advance(time.Second) // A separate tap, outside the double-click interval.
	if !app.Exists(bar) || a.callPinnedTile.GetUntracked() != "" {
		t.Fatal("first tap should only reveal controls")
	}
	if got := app.Find("id:call-stream-surface-share"); got != surface || got.WindowFrame() != before {
		t.Fatal("hiding and revealing controls remounted or resized the stream")
	}
	app.Touch(tile, at).Lift()
	app.Advance(motionNormal)
	if app.Exists(bar) || a.callPinnedTile.GetUntracked() != "" || a.callStage.GetUntracked() != callStageDocked {
		t.Fatal("second tap should only hide controls")
	}
	if got := app.Find("id:call-stream-surface-share"); got != surface || got.WindowFrame() != before {
		t.Fatal("tapping the docked spotlight remounted or resized the stream")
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

func TestCallStageOverlayMousePress(t *testing.T) {
	a, app := newScreenStage(t)
	app.SetEnvironment(core.Environment{Locale: "en-US", OS: core.OSLinux, Pointer: core.PointerFine})
	app.Advance(videoControlsHideDelay + motionNormal)
	app.Settle()
	const tile = "id:call-tile-stream:share"
	app.Press(tile)
	app.Advance(motionNormal)
	app.Find("id:call-stage-controls")
	if a.callPinnedTile.GetUntracked() != "" {
		t.Fatal("clicking the spotlight pinned it")
	}
	app.Advance(time.Second)
	app.DoublePress(tile)
	if a.callStage.GetUntracked() != callStageExpanded {
		t.Fatal("double click did not expand the stage")
	}
	app.Advance(time.Second)
	app.Press(tile)
	app.Advance(motionNormal)
	if app.Exists("id:call-stage-controls") || a.callStage.GetUntracked() != callStageExpanded || a.callPinnedTile.GetUntracked() != "" {
		t.Fatal("clicking the expanded spotlight should only hide controls")
	}
}

func TestCallStageGridTouchAndPin(t *testing.T) {
	a, app := newScreenStage(t)
	app.SetEnvironment(core.Environment{Locale: "en-US", OS: core.OSAndroid, Idiom: core.IdiomPhone, Pointer: core.PointerCoarse})
	app.Post(func() { a.callLayout.Set(callLayoutGrid) })
	app.Settle()
	const tile = "id:call-stage-grid >> id:call-tile-stream:share"
	const bar = "id:call-stage-controls"
	surface := app.Find("id:call-stream-surface-share")
	before := surface.WindowFrame()
	for _, visible := range []bool{false, true} {
		app.Touch(tile, core.Point{X: 40, Y: 32}).Lift()
		app.Advance(time.Second)
		if app.Exists(bar) != visible || a.callPinnedTile.GetUntracked() != "" || !app.Exists(tile) {
			t.Fatalf("tap should leave the grid intact with controls visible = %v", visible)
		}
		if got := app.Find("id:call-stream-surface-share"); got != surface || got.WindowFrame() != before {
			t.Fatal("tapping the grid remounted or resized the stream")
		}
	}
	app.Press(tile + " >> label:Pin")
	app.Settle()
	app.Find("id:call-stage-spotlight >> id:call-tile-stream:share")
	app.Press("id:call-stage-spotlight >> label:Unpin")
	app.Settle()
	app.Find(tile)
}

func TestCallStageOverlayFollowsLiveStreams(t *testing.T) {
	a, app := newScreenStage(t)
	const bar = "id:call-stage-controls"
	setCamera := func(muted bool) {
		app.Post(func() {
			st := a.activeCall.GetUntracked()
			st.Streams = []state.CallStream{{ID: "camera", MemberID: "alice", Kind: state.CallStreamCamera, Muted: muted}}
			a.activeCall.Set(st)
		})
		app.Settle()
	}
	app.Advance(videoControlsHideDelay + motionNormal)
	setCamera(true)
	app.Advance(videoControlsHideDelay + motionNormal)
	grid := app.Find("id:call-stage-grid").WindowFrame()
	if controls := app.Find(bar).WindowFrame(); controls.Origin.Y < grid.Origin.Y+grid.Size.Height {
		t.Fatalf("voice controls %v overlap grid %v", controls, grid)
	}
	setCamera(false)
	grid = app.Find("id:call-stage-grid").WindowFrame()
	if controls := app.Find(bar).WindowFrame(); controls.Origin.Y >= grid.Origin.Y+grid.Size.Height {
		t.Fatalf("camera controls %v left space below grid %v", controls, grid)
	}
	app.Advance(videoControlsHideDelay)
	app.Advance(motionNormal)
	if app.Exists(bar) || app.Find("id:call-stage-grid").WindowFrame() != grid {
		t.Fatal("camera controls did not hide in place")
	}
}

func TestCallStageOverlayInteractionHolds(t *testing.T) {
	_, app := newScreenStage(t)
	const bar = "id:call-stage-controls"
	const idle = videoControlsHideDelay + motionNormal
	app.Hover("id:call-stage-leave")
	app.Advance(idle)
	app.Find(bar)
	app.HoverOut()
	app.Advance(idle)
	app.Settle()
	if app.Exists(bar) {
		t.Fatal("controls stayed visible after the pointer left")
	}
	app.Hover("id:call-tile-stream:share")
	app.Advance(motionNormal)
	app.Press("id:call-stage-devices")
	app.HoverOut()
	app.Advance(idle)
	app.Find("role:menu")
	app.FindMounted(bar)
	app.Key("escape")
	app.Settle()
	app.Focus("id:call-stage-leave")
	app.Advance(idle)
	app.Find(bar)
}

func TestCallStageOverlayHeldTouch(t *testing.T) {
	_, app := newScreenStage(t)
	const bar = "id:call-stage-controls"
	app.Advance(videoControlsHideDelay - motionQuick)
	finger := app.Touch("id:call-stage-devices", core.Point{X: 10, Y: 10})
	app.Advance(motionQuick + motionNormal)
	if !app.Exists(bar) {
		t.Fatal("controls disappeared under a finger")
	}
	finger.Cancel()
	app.Advance(videoControlsHideDelay)
	app.Advance(motionNormal)
	if app.Exists(bar) || app.Exists("role:menu") {
		t.Fatal("cancelled touch should release the controls without opening a menu")
	}
}

func TestCallStageOverlayScreenReader(t *testing.T) {
	_, app := newScreenStage(t)
	env := core.Environment{Locale: "en-US", OS: core.OSLinux, ReduceMotion: true}
	app.SetEnvironment(env)
	app.Advance(videoControlsHideDelay)
	if len(app.QueryMounted("id:call-stage-controls")) != 0 {
		t.Fatal("reduced motion should skip the exit fade")
	}
	env.ScreenReader = true
	app.SetEnvironment(env)
	app.Advance(2 * videoControlsHideDelay)
	app.Find("id:call-stage-controls")
}
