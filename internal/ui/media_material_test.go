// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/state"
)

func checkMediaToolbar(t *testing.T, app *nsgotest.App, env core.Environment, bar string, controls ...string) {
	t.Helper()
	env.ReduceTransparency = true
	app.SetEnvironment(env)
	app.Settle()
	if st := app.Find(bar).Style; st.Glass != core.GlassNone || st.GlassInteractive {
		t.Fatalf("%s kept glass with reduced transparency", bar)
	}
	frame := app.Find(bar).WindowFrame()
	buttons := make(map[string]core.Bounds)
	for _, sel := range controls {
		buttons[sel] = app.Find(bar + " >> " + sel).WindowFrame()
	}

	env.ReduceTransparency = false
	app.SetEnvironment(env)
	app.Settle()
	v := app.Find(bar)
	if st := v.Style; st.Glass != core.GlassRegular || st.GlassInteractive || st.Clip || st.Background != core.Transparent || st.BorderWidth > 0 && st.BorderColor != core.Transparent {
		t.Fatalf("%s: glass=%v interactive=%v clip=%v background=%v border=%v", bar, st.Glass, st.GlassInteractive, st.Clip, st.Background, st.BorderColor)
	}
	if got := v.WindowFrame(); got != frame {
		t.Fatalf("%s moved from %v to %v", bar, frame, got)
	}
	for sel, before := range buttons {
		child := app.Find(bar + " >> " + sel)
		if child.Style.Glass != core.GlassNone || child.Style.GlassInteractive {
			t.Errorf("%s has its own glass", sel)
		}
		if got := child.WindowFrame(); got != before || got.Origin.X < frame.Origin.X || got.Origin.X+got.Size.Width > frame.Origin.X+frame.Size.Width {
			t.Errorf("%s: frame %v, previously %v, toolbar %v", sel, got, before, frame)
		}
	}
}

func TestVideoHUDMaterial(t *testing.T) {
	path := writeTestWebM(t, false)
	for _, os := range []core.OS{core.OSMacOS, core.OSIOS} {
		t.Run(string(os), func(t *testing.T) {
			a, app, _ := startVideoTestApp(t, path)
			env := core.Environment{Locale: "en-US", OS: os, OSVersion: core.OSVersion{Major: 26}, Idiom: core.IdiomDesktop, ReduceMotion: true}
			if os == core.OSIOS {
				env.Idiom = core.IdiomPhone
				app.Resize(320, 700)
			}
			app.SetEnvironment(env)
			waitForVideoCond(t, app, "playback", func() bool { return app.Exists("label:Pause video") })
			app.Press("id:video-play-toggle")
			waitForVideoCond(t, app, "pause", func() bool { return app.Exists("label:Play video") })

			const bar = "id:video-controls-bar"
			if os == core.OSMacOS {
				if st := app.Find(bar).Style; st.Glass != core.GlassNone || st.Background != a.roles().Popover || st.BorderColor != a.roles().Border {
					t.Fatal("windowed player lost its popover styling")
				}
				app.Key("f")
				app.Advance(motionNav)
			}
			checkMediaToolbar(t, app, env, bar,
				"id:video-play-toggle", "id:video-scrubber", "id:video-mute-toggle", "id:video-options-toggle")
			if os == core.OSIOS {
				app.Press("id:video-surface")
				app.Advance(motionNormal)
				if app.Find("id:video-controls-overlay").Style.Opacity != 0 || len(app.QueryMounted(bar)) != 0 {
					t.Fatal("hidden player controls kept glass")
				}
				app.Press("id:video-surface")
				app.Advance(motionNormal)
				if app.Find(bar).Style.Glass != core.GlassRegular {
					t.Fatal("revealing player controls did not restore glass")
				}

				env.ReduceMotion = false
				app.SetEnvironment(env)
				app.Settle()
				id := app.Find(bar).ID
				app.Press("id:video-surface")
				app.Advance(motionQuick / 2)
				if v := app.FindMounted(bar); v.ID != id || v.Style.Glass != core.GlassRegular {
					t.Fatal("player controls switched material during fade-out")
				}
				app.Press("id:video-surface")
				app.Advance(motionNormal)
				if app.Find(bar).ID != id || len(app.QueryMounted(bar)) != 1 {
					t.Fatal("reversing fade-out replaced the toolbar")
				}
				app.Press("id:video-surface")
				app.Advance(motionNormal)
				if len(app.QueryMounted(bar)) != 0 {
					t.Fatal("faded player controls stayed mounted")
				}
			}
		})
	}
}

func TestCallStageToolbarMaterial(t *testing.T) {
	a, app := newCallTestApp(t, nil)
	app.Post(func() {
		a.activeCall.Set(state.ActiveCall{
			RoomID:       "!call:example.org",
			Phase:        state.CallConnected,
			Muted:        true,
			Capabilities: state.CallCapabilities{Audio: true, Video: true, ScreenShare: true, ScreenAudio: true},
		})
	})
	app.Settle()
	env := core.Environment{Locale: "en-US", OS: core.OSMacOS, OSVersion: core.OSVersion{Major: 26}, Idiom: core.IdiomDesktop, ReduceMotion: true}
	const bar = "id:call-stage-controls"
	app.SetEnvironment(env)
	app.Resize(320, 700)
	a.selectRoom("!call:example.org")
	app.Advance(motionNav)
	checkVoice := func() {
		t.Helper()
		if st := app.Find(bar).Style; st.Glass != core.GlassNone || st.Background != 0 || st.BorderWidth != 0 {
			t.Fatal("voice controls should stay flat even when video is available")
		}
	}
	checkVoice()
	setStream := func(muted bool) {
		app.Post(func() {
			call := a.activeCall.Get()
			call.LocalMemberID = "alice"
			call.Streams = []state.CallStream{{ID: "cam", MemberID: "alice", Kind: state.CallStreamCamera, Muted: muted}}
			a.activeCall.Set(call)
		})
		app.Settle()
	}
	setStream(false)
	env.ReduceTransparency = true
	app.SetEnvironment(env)
	app.Settle()
	if st := app.Find(bar).Style; st.Background != a.roles().Popover || st.BorderColor != a.roles().Border {
		t.Fatal("reduced transparency should restore the opaque popover")
	}
	checkMediaToolbar(t, app, env, bar,
		"label:Unmute", "id:call-camera-toggle", "id:call-screenshare-toggle",
		"id:call-screenaudio-toggle", "id:call-stage-devices", "id:call-stage-leave")
	if app.Find(bar+" >> label:Unmute").Style.Background != a.roles().Active {
		t.Fatal("muted microphone lost its selected background")
	}
	app.Hover("id:call-stage-leave")
	app.Advance(motionMicro)
	if app.Find("id:call-stage-leave").Style.Background != a.roles().Danger {
		t.Fatal("leave hover lost its destructive background")
	}
	setStream(true)
	checkVoice()
	app.Resize(1200, 700)
	app.Advance(motionNav)
	app.Press("id:call-stage-collapse")
	app.Settle()
	dockLeave := app.Find("id:call-bar >> id:call-dock-leave")
	if dockLeave.Style.Glass != core.GlassNone || dockLeave.Parent.Style.Glass != core.GlassNone {
		t.Fatal("sidebar call dock gained glass")
	}
}

func TestCallStageControlTargets(t *testing.T) {
	for _, tc := range []struct {
		os   core.OS
		size core.Points
	}{
		{core.OSIOS, 44},
		{core.OSAndroid, 48},
	} {
		t.Run(string(tc.os), func(t *testing.T) {
			a, app := newCallTestApp(t, nil)
			app.SetEnvironment(core.Environment{OS: tc.os, OSVersion: core.OSVersion{Major: 26}, Idiom: core.IdiomPhone, Locale: "en-US", ReduceMotion: true})
			app.Resize(320, 700)
			a.selectRoom("!call:example.org")
			app.Advance(motionNav)
			const bar = "id:call-stage-controls"
			check := func(extra ...string) {
				t.Helper()
				frame := app.Find(bar).WindowFrame()
				right := frame.Origin.X
				if right < 0 || right+frame.Size.Width > 320 {
					t.Fatalf("controls outside 320pt window: %v", frame)
				}
				buttons := append([]string{"label:Mute"}, extra...)
				for _, sel := range append(buttons, "id:call-stage-devices", "id:call-stage-leave") {
					b := app.Find(bar + " >> " + sel).WindowFrame()
					if b.Size.Width != tc.size || b.Size.Height != tc.size || b.Origin.X < right || b.Origin.X+b.Size.Width > frame.Origin.X+frame.Size.Width ||
						b.Origin.Y < frame.Origin.Y || b.Origin.Y+b.Size.Height > frame.Origin.Y+frame.Size.Height {
						t.Errorf("%s: expected %v square after %v inside %v, got %v", sel, tc.size, right, frame, b)
					}
					right = b.Origin.X + b.Size.Width
				}
			}
			app.Post(func() {
				a.activeCall.Set(state.ActiveCall{RoomID: "!call:example.org", Phase: state.CallConnected, Capabilities: state.CallCapabilities{Audio: true}})
			})
			app.Settle()
			check()
			app.Post(func() {
				call := a.activeCall.Get()
				call.Capabilities = state.CallCapabilities{Audio: true, Video: true, ScreenShare: true, ScreenAudio: true}
				call.Streams = []state.CallStream{{ID: "screen", MemberID: "alice", Kind: state.CallStreamScreen}}
				a.activeCall.Set(call)
			})
			app.Settle()
			check("id:call-camera-toggle", "id:call-screenshare-toggle", "id:call-screenaudio-toggle")
			st := app.Find(bar).Style
			if tc.os == core.OSIOS && st.Glass != core.GlassRegular || tc.os == core.OSAndroid && (st.Glass != core.GlassNone || st.Background != a.roles().Popover) {
				t.Fatalf("unexpected screen-share controls: glass=%v background=%v", st.Glass, st.Background)
			}
		})
	}
}
