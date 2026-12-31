// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestVideoNativeOptionsHUD(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless popup dismissal")
	}
	_, app, _ := startVideoTestApp(t, writeTestWebM(t, true))
	app.SetEnvironment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en-US"})
	waitForVideoCond(t, app, "playing video", func() bool { return app.Exists(`label:"Pause video"`) })
	const trigger = "id:video-options-toggle"
	app.Press(trigger)
	if loop := menuItemAt(t, app.PopupMenu, "Loop"); !loop.Checkable || loop.Radio || loop.Checked {
		t.Fatalf("unexpected loop item: %+v", loop)
	}
	app.ChoosePopup("Loop")
	if app.Find(trigger).Props.Expanded {
		t.Fatal("selection left the options menu open")
	}
	app.DoublePress("id:video-surface")
	app.Advance(motionNormal)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatal("expected fullscreen controls")
	}
	app.Press(trigger)
	if !menuItemAt(t, app.PopupMenu, "Loop").Checked || !menuItemAt(t, app.PopupMenu, "1x").Checked {
		t.Fatal("fullscreen menu lost playback settings")
	}
	app.ChoosePopup("1.5x")
	app.HoverOut()
	app.Advance(videoControlsHideDelay + motionNormal)
	if app.Find("id:video-controls-overlay").Style.Opacity > 0.01 {
		t.Fatal("selection kept the controls pinned")
	}
	app.Hover("id:video-surface")
	app.Advance(motionNormal)
	app.Press(trigger)
	if rate := menuItemAt(t, app.PopupMenu, "1.5x"); !rate.Radio || !rate.Checked || menuItemAt(t, app.PopupMenu, "1x").Checked {
		t.Fatalf("reopened rate item: %+v", rate)
	}
	app.HoverOut()
	app.Advance(videoControlsHideDelay + motionNormal)
	if !app.Find(trigger).Props.Expanded || app.Find("id:video-controls-overlay").Style.Opacity != 1 {
		t.Fatal("controls hid while choosing an option")
	}
	app.ClosePopup()
	app.Advance(videoControlsHideDelay + motionNormal)
	if app.Find("id:video-controls-overlay").Style.Opacity > 0.01 {
		t.Fatal("cancellation kept the controls pinned")
	}
}

func TestVideoNativeSubtitleSelection(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless Android popup menus")
	}
	path := writeTestWebM(t, false)
	srt := filepath.Join(t.TempDir(), "captions.srt")
	if err := os.WriteFile(srt, []byte("1\n00:00:00,000 --> 00:00:01,000\nHello\n\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clk := core.NewManualClock(time.Unix(0, 0))
	a := &App{}
	attachTestAudio(a, clk)
	var session *videoSession
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		session = a.openVideoSession(cx, videoSource{path: path}, nil, core.NewSignal(cx, lightboxRequest{}))
		return a.videoPlayerView(cx, session, cx.Env().Window, nil)
	}, nsgotest.Size(840, 600), nsgotest.Clock(clk), nsgotest.Environment(core.Environment{OS: core.OSAndroid, Locale: "en-US"}))
	waitForVideoCond(t, app, "video tracks", func() bool { return session.player.Info() != nil })
	const trigger = "id:video-options-toggle"
	app.Press(trigger)
	if got := len(app.PopupMenu); got != len(videoPlaybackRates)+2 {
		t.Fatalf("menu without tracks has %d items", got)
	}
	app.ClosePopup()
	if err := session.player.AddSubtitles(srt); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	app.Press(trigger)
	tracks := menuItemAt(t, app.PopupMenu, "Subtitles").Items
	if len(tracks) != 2 || tracks[0].Label != "Off" || !tracks[0].Checked || !tracks[1].Radio || tracks[1].Checked {
		t.Fatalf("subtitle options: %+v", tracks)
	}
	app.ChoosePopup("Subtitles", tracks[1].Label)
	app.Press(trigger)
	if session.player.SubtitleTrack() < 0 || !menuItemAt(t, app.PopupMenu, "Subtitles", tracks[1].Label).Checked {
		t.Fatal("selected subtitle track was not active on reopen")
	}
	app.ChoosePopup("Subtitles", "Off")
	if session.player.SubtitleTrack() >= 0 {
		t.Fatal("Off did not disable subtitles")
	}
}

func TestVideoAudioTrackOptions(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless platform menus")
	}
	for _, platform := range []core.OS{core.OSWindows, core.OSIOS} {
		t.Run(string(platform), func(t *testing.T) {
			var snapshot *core.Signal[videoPlayback]
			st := videoPlayback{videoPlaybackSettings: videoPlaybackSettings{rate: 1, audioTrack: 8}}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				snapshot = core.NewSignal(cx, st)
				p := player.New(cx)
				cx.Cleanup(p.Close)
				return (&App{}).videoPlayerView(cx, &videoSession{player: p, snapshot: snapshot}, cx.Env().Window, nil)
			}, nsgotest.Size(840, 600), desktopEnv(platform))
			const trigger = "id:video-options-toggle"
			if platform == core.OSIOS {
				app.Press(trigger)
				app.Advance(motionPopover)
				if len(app.PopupMenu) != 0 || !app.Exists(`text:"Playback speed"`) || !app.Exists("role:menuitemcheckbox Loop") || app.Exists(`text:"Audio track"`) {
					t.Fatal("expected Adw playback options without track groups")
				}
			}
			st.tracks = &videoTracks{audio: []player.Track{{ID: 2, Title: "Main"}, {ID: 8, Title: "Commentary"}}}
			snapshot.Set(st)
			app.Settle()
			if platform == core.OSIOS {
				if !app.Exists(`text:"Audio track"`) || !app.Find("role:menuitemradio Commentary").Props.Checked {
					t.Fatal("open Adw menu missed the new audio group")
				}
				return
			}
			app.Press(trigger)
			if !menuItemAt(t, app.PopupMenu, "Audio track", "Commentary").Checked || menuItemAt(t, app.PopupMenu, "Audio track", "Main").Checked {
				t.Fatal("audio selection did not follow track IDs")
			}
		})
	}
}
