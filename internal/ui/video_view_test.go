// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
	"github.com/nsgo-dev/nsgo-media/player"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
)

// writeTestWebM writes a short synthetic VP9 WebM video with FFmpeg, optionally
// including an Opus audio track, so videoStage UI tests run in the Nix sandbox.
func writeTestWebM(t *testing.T, withAudio bool) string {
	t.Helper()
	const (
		w, h       = 64, 64
		fps        = 15
		frames     = 30 // 2 seconds
		sampleRate = 48000
	)
	path := filepath.Join(t.TempDir(), "clip.webm")
	cfg := mediafile.VideoConfig{
		Video: mediafile.VideoStream{Width: w, Height: h, RateNum: fps},
	}
	if withAudio {
		cfg.Audio = &mediafile.AudioStream{SampleRate: sampleRate, Channels: 1}
	}
	vw, err := mediafile.CreateVideo(path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	audioPerFrame := make([]float32, sampleRate/fps)
	for f := range frames {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(f*8), byte(i), 128, 255
		}
		if err := vw.WriteVideo(img); err != nil {
			_ = vw.Abort()
			t.Fatal(err)
		}
		if withAudio {
			if err := vw.WriteAudio(audioPerFrame); err != nil {
				_ = vw.Abort()
				t.Fatal(err)
			}
		}
	}
	if err := vw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func startVideoTestApp(t *testing.T, videoPath string) (*App, *nsgotest.App, *state.Message) {
	t.Helper()
	st := state.NewStore()
	rid := id.RoomID("!video:example.org")
	vidMsg := &state.Message{
		EventID:    "$vid1",
		RoomID:     rid,
		MsgType:    "m.video",
		MediaMXC:   "mxc://example.org/vid1",
		MediaMime:  "video/webm",
		Body:       "clip.webm",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@bob:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Video Room"}
		s.Timelines[rid] = []*state.Message{vidMsg}
	})

	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetInitialRoom(rid)
	a.videoFileFn = func(_ context.Context, _ media.FileRef) (string, error) {
		return videoPath, nil
	}
	clk := core.NewManualClock(time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC))
	attachTestAudio(a, clk)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Clock(clk), nsgotest.Idiom(core.IdiomDesktop))
	a.lightbox.Set(lightboxTargetFromMessage(vidMsg))
	return a, app, vidMsg
}

func waitForVideoCond(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.Advance(50 * time.Millisecond)
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestVideoStagePlaybackControlsAndCleanup(t *testing.T) {
	videoPath := writeTestWebM(t, true)

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

	a, app, _ := startVideoTestApp(t, videoPath)

	waitForVideoCond(t, app, "video controls to mount", func() bool {
		return app.Exists("id:video-play-toggle") &&
			app.Exists("id:video-scrubber") &&
			app.Exists("id:video-mute-toggle") &&
			app.Exists("id:video-options-toggle")
	})

	waitForVideoCond(t, app, "player to start playing", func() bool {
		return app.Exists(`label:"Pause video"`)
	})

	// Toggle pause -> label changes to "Play video".
	app.Press("id:video-play-toggle")
	app.Advance(60 * time.Millisecond)
	if !app.Exists(`label:"Play video"`) {
		t.Fatal("expected Play video label after pause")
	}

	// Toggle mute -> label changes from "Mute" to "Unmute", and persists on App.
	if !app.Exists(`label:"Mute"`) {
		t.Fatal("expected initial Mute label")
	}
	app.Press("id:video-mute-toggle")
	app.Advance(20 * time.Millisecond)
	if !app.Exists(`label:"Unmute"`) {
		t.Fatal("expected Unmute label after mute toggle")
	}
	if !a.videoMuted {
		t.Fatal("expected App.videoMuted to persist muted state")
	}

	// Seek via scrubber press.
	app.Press("id:video-scrubber")
	app.Advance(60 * time.Millisecond)

	// Resume playback.
	app.Press("id:video-play-toggle")
	app.Advance(60 * time.Millisecond)
	if !app.Exists(`label:"Pause video"`) {
		t.Fatal("expected Pause video label after resume")
	}

	// Close lightbox -> unmounts videoStage and must stop all player goroutines.
	a.lightbox.Set(nil)
	app.Advance(100 * time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseGoroutines+6 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > baseGoroutines+6 {
		t.Fatalf("goroutines after unmount = %d, base = %d (possible leak)", after, baseGoroutines)
	}
}

func TestVideoStageNoAudioTrackDisablesMute(t *testing.T) {
	videoPath := writeTestWebM(t, false)
	_, app, _ := startVideoTestApp(t, videoPath)

	waitForVideoCond(t, app, "no-audio mute label", func() bool {
		return app.Exists(`label:"No audio track"`)
	})

	if !app.Find("id:video-mute-toggle").Props.Disabled {
		t.Fatal("expected mute button to be disabled when video has no audio track")
	}
	if !app.Exists(`label:"No audio track"`) {
		t.Fatal("expected mute button to keep No audio track label")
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
			app.Press(trigger)
			app.Advance(motionPopover)
			if len(app.PopupMenu) != 0 || !app.Exists(`text:"Playback speed"`) || !app.Exists("role:menuitemcheckbox Loop") || app.Exists(`text:"Audio track"`) {
				t.Fatal("expected Adw playback options without track groups")
			}
			st.tracks = &videoTracks{audio: []player.Track{{ID: 2, Title: "Main"}, {ID: 8, Title: "Commentary"}}}
			snapshot.Set(st)
			app.Settle()

			if !app.Exists(`text:"Audio track"`) || !app.Find("role:menuitemradio Commentary").Props.Checked || app.Find("role:menuitemradio Main").Props.Checked {
				t.Fatal("open Adw menu missed the new audio group")
			}
		})
	}
}

func TestVideoStageShortcutsAndOptions(t *testing.T) {
	videoPath := writeTestWebM(t, true)
	a, app, _ := startVideoTestApp(t, videoPath)

	waitForVideoCond(t, app, "player to start playing", func() bool {
		return app.Exists(`label:"Pause video"`)
	})

	// Space toggles pause and flashes center feedback.
	app.Key("space")
	app.Advance(50 * time.Millisecond)
	if !app.Exists(`label:"Play video"`) {
		t.Fatal("expected Space key to pause playback")
	}

	// 'm' toggles mute.
	app.Key("m")
	app.Advance(30 * time.Millisecond)
	if !app.Exists(`label:"Unmute"`) || !a.videoMuted {
		t.Fatal("expected m key to mute playback")
	}

	// Arrow up unmutes and adjusts volume.
	app.Key("up")
	app.Advance(30 * time.Millisecond)
	if !app.Exists(`label:"Mute"`) || a.videoMuted {
		t.Fatal("expected up key to unmute and adjust volume")
	}

	// Open playback options menu and pick 1.5x speed.
	app.Press("id:video-options-toggle")
	app.Advance(50 * time.Millisecond)
	waitForVideoCond(t, app, "options menu items", func() bool {
		return app.Exists(`text:"1.5x"`) && app.Exists(`text:"Loop"`)
	})
	app.Press(`text:"1.5x"`)
	app.Advance(50 * time.Millisecond)
	if !app.Exists(`text:"1.5x"`) {
		t.Fatal("expected active 1.5x speed indicator in options trigger")
	}
}

func TestVideoStageTouchNavigationBeforePlayback(t *testing.T) {
	a, app := openLightboxGallery(t, core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone})
	gallery := a.lightbox.Get().Gallery
	video := &lightboxTarget{IsVideo: true, MXC: "mxc://example.org/vid1", Gallery: gallery, GalleryIndex: 2}
	a.lightbox.Set(video)
	app.Advance(lightboxHintDuration + motionNormal)
	if app.Find("label:Previous").Style.Opacity != 0 {
		t.Fatal("navigation stayed visible before playback")
	}
	app.Touch("id:lightbox-stage", core.Point{X: 150, Y: 150}).Lift()
	app.Advance(motionNormal)
	if app.Find("label:Previous").Style.Opacity != 1 {
		t.Fatal("tap did not reveal navigation before playback")
	}
}

func TestVideoStageTouchGallery(t *testing.T) {
	path := writeTestWebM(t, false)
	a, app := openLightboxGallery(t, core.Environment{OS: core.OSAndroid, Idiom: core.IdiomPhone})
	a.videoFileFn = func(context.Context, media.FileRef) (string, error) { return path, nil }
	gallery := a.lightbox.Get().Gallery
	gallery[2] = &lightboxTarget{IsVideo: true, MXC: "mxc://example.org/vid1", MIME: "video/webm", Gallery: gallery, GalleryIndex: 2}
	a.lightbox.Set(gallery[2])
	waitForVideoCond(t, app, "video playback", func() bool { return app.Exists("label:Pause video") })
	app.Press("id:video-play-toggle")
	waitForVideoCond(t, app, "pause", func() bool { return app.Exists("label:Play video") })
	app.Press("id:video-surface")
	app.Advance(motionNormal)
	if app.Find("label:Previous").Style.Opacity != 0 {
		t.Fatal("tap did not hide navigation on a paused video")
	}
	app.Press("id:video-surface")
	app.Advance(motionNormal)
	if app.Find("label:Previous").Style.Opacity != 1 {
		t.Fatal("tap did not restore video navigation")
	}
	f := app.Touch("id:video-scrubber", core.Point{X: 5, Y: 6})
	f.Move(core.Point{X: 80, Y: 6})
	f.Lift()
	if a.lightbox.Get() != gallery[2] {
		t.Fatal("scrubbing navigated away from the video")
	}
	f = app.Touch("id:video-surface", core.Point{X: 80, Y: 150})
	f.Move(core.Point{X: 180, Y: 150})
	f.Lift()
	if a.lightbox.Get() != gallery[1] {
		t.Fatal("swipe did not return to the previous picture")
	}
}

func TestVideoStageDoubleClickFullscreenAndAutoHideChrome(t *testing.T) {
	videoPath := writeTestWebM(t, true)
	_, app, _ := startVideoTestApp(t, videoPath)

	waitForVideoCond(t, app, "player to start playing", func() bool {
		return app.Exists(`label:"Pause video"`)
	})

	// Enable looping so the 2s clip stays playing past the 3s auto-hide delay.
	app.Press("id:video-options-toggle")
	app.Advance(40 * time.Millisecond)
	waitForVideoCond(t, app, "loop menu item", func() bool {
		return app.Exists(`text:"Loop"`)
	})
	app.Press(`text:"Loop"`)
	app.Advance(40 * time.Millisecond)

	// Double-clicking the video surface enters fullscreen without pausing.
	app.DoublePress("id:video-surface")
	app.Advance(50 * time.Millisecond)
	if !app.Exists("id:lightbox-fullscreen-controls") {
		t.Fatal("expected double-click on video surface to enter fullscreen")
	}
	if !app.Exists(`label:"Pause video"`) {
		t.Fatal("expected double-click fullscreen toggle to keep video playing")
	}

	app.HoverOut()
	app.Advance(videoControlsHideDelay + motionNormal)
	if got := app.Find("id:video-controls-overlay").Style.Opacity; got > 0.01 {
		t.Fatalf("controls overlay opacity after hide delay = %v, want 0", got)
	}
	if got := app.FindMounted("id:lightbox-fullscreen-controls").Style.Opacity; got > 0.01 {
		t.Fatalf("fullscreen controls opacity after hide delay = %v, want 0", got)
	}
	app.Hover("id:video-surface")
	app.Advance(motionNormal)
	if app.Find("id:video-controls-overlay").Style.Opacity != 1 || len(app.QueryMounted("id:lightbox-fullscreen-bar")) != 0 {
		t.Fatal("moving in the middle should reveal only the player controls")
	}
}

func TestVideoStageErrorFallback(t *testing.T) {
	badFile := filepath.Join(t.TempDir(), "corrupt.webm")
	if err := os.WriteFile(badFile, []byte("not a valid video"), 0o600); err != nil {
		t.Fatal(err)
	}

	st := state.NewStore()
	rid := id.RoomID("!video-err:example.org")
	vidMsg := &state.Message{
		EventID:    "$vid-bad",
		RoomID:     rid,
		MsgType:    "m.video",
		MediaMXC:   "mxc://example.org/vid-bad",
		MediaMime:  "video/webm",
		Body:       "corrupt.webm",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@bob:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Video Room"}
		s.Timelines[rid] = []*state.Message{vidMsg}
	})

	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, config.NewPrefsStore(nil, prefs), st)
	a.SetInitialRoom(rid)
	a.videoFileFn = func(_ context.Context, _ media.FileRef) (string, error) {
		return badFile, nil
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	a.lightbox.Set(lightboxTargetFromMessage(vidMsg))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		app.Advance(50 * time.Millisecond)
		if app.Exists(`text:"Can't play this video"`) {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("expected video error status page for corrupt video file")
}
