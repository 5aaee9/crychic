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
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix/media"
	"crychic/internal/state"
)

// writeTestWebM writes a short synthetic VP9 WebM video with FFmpeg, as
// the app plays it, so videoStage UI tests run in the Nix sandbox.
func writeTestWebM(t *testing.T) string {
	t.Helper()
	const (
		w, h   = 64, 64
		fps    = 15
		frames = 30 // 2 seconds
	)
	path := filepath.Join(t.TempDir(), "clip.webm")
	vw, err := mediafile.CreateVideo(path, mediafile.VideoConfig{Video: mediafile.VideoStream{Width: w, Height: h, RateNum: fps}})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for f := range frames {
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = byte(f*8), byte(i), 128, 255
		}
		if err := vw.WriteVideo(img); err != nil {
			_ = vw.Abort()
			t.Fatal(err)
		}
	}
	if err := vw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestVideoStagePlaybackControlsAndCleanup(t *testing.T) {
	videoPath := writeTestWebM(t)

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()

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

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	a.lightbox.Set(lightboxTargetFromMessage(vidMsg))

	waitFor := func(desc string, cond func() bool) {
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

	waitFor("video controls to mount", func() bool {
		return app.Exists("id:video-play-toggle") && app.Exists("id:video-scrubber") && app.Exists("id:video-mute-toggle")
	})

	waitFor("player to start playing", func() bool {
		return app.Exists("label:\"Pause video\"")
	})

	// Toggle pause -> label changes to "Play video".
	app.Press("id:video-play-toggle")
	app.Advance(60 * time.Millisecond)
	if !app.Exists("label:\"Play video\"") {
		t.Fatal("expected Play video label after pause")
	}

	// Toggle mute -> label changes from "Mute" to "Unmute".
	if !app.Exists("label:\"Mute\"") {
		t.Fatal("expected initial Mute label")
	}
	app.Press("id:video-mute-toggle")
	app.Advance(20 * time.Millisecond)
	if !app.Exists("label:\"Unmute\"") {
		t.Fatal("expected Unmute label after mute toggle")
	}

	// Seek via scrubber press.
	app.Press("id:video-scrubber")
	app.Advance(60 * time.Millisecond)

	// Resume playback.
	app.Press("id:video-play-toggle")
	app.Advance(60 * time.Millisecond)
	if !app.Exists("label:\"Pause video\"") {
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
