// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
	"testing"
	"time"
)

func TestMeshVideoAndScreen(t *testing.T) {
	n := &meshNet{meshes: map[string]*mesh{}, sent: map[rtcwire.MeshKind]int{}}
	a, b := newMeshTestPeer(t, n, "a"), newMeshTestPeer(t, n, "b")
	local := func(id string, m *mesh) *call {
		c := NewController(zerolog.Nop())
		k := &call{ctx: t.Context(), mesh: m, ctl: c, session: &calls.CallSession{MemberID: id, FullMesh: true}, members: map[string]calls.CallMember{meshIdentity("a"): {MemberID: "a"}}}
		c.call = k
		return k
	}
	sender, receiver := local("a", a.m), local("b", b.m)
	inspect(t, b.m, func() {
		b.m.onVideo = receiver.meshVideoTrack
		b.m.muteVideo = receiver.muteVideo
	})
	b.m.sync()
	a.m.sync()
	waitFor(t, "mesh connection", func() bool {
		var up bool
		inspect(t, a.m, func() { c := a.m.pubs["b"]; up = c != nil && c.switched })
		return up
	})
	start := func(kind state.CallStreamKind, channel int, options VideoOptions) func() {
		ctx, cancel := context.WithCancel(t.Context())
		v := &videoCapture{options: options, kind: kind, ctx: ctx, cancel: cancel, frames: make(chan bgraFrame, 1)}
		sender.video.Lock()
		sender.video.local[kind] = v
		sender.video.Unlock()
		const w, h = 960, 540
		f := bgraFrame{make([]byte, w*h*4), w, h, w * 4}
		for i := channel; i < len(f.pixels); i += 4 {
			f.pixels[i] = 255
		}
		v.offer(f)
		done := make(chan error, 1)
		go func() { done <- sender.sendVideo(v) }()
		return func() {
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("encoder did not stop")
			}
		}
	}
	camera := start(state.CallStreamCamera, 2, VideoOptions{Height: 540, FPS: 15})
	screen := start(state.CallStreamScreen, 0, VideoOptions{Height: 360, FPS: 30})
	waitFor(t, "both decoded tracks", func() bool { return len(receiver.ctl.State().Streams) == 2 })
	checkHardwareTracks(t, receiver)
	for _, s := range receiver.ctl.State().Streams {
		read, release := receiver.ctl.WatchVideo(s.ID, make(chan struct{}, 1))
		if read == nil {
			t.Fatal("missing video")
		}
		frame := read()
		release()
		wantHeight := 540
		if s.Kind == state.CallStreamScreen {
			wantHeight = 360
		}
		if frame.Bounds().Dy() != wantHeight {
			t.Fatalf("stream %v: got %v, want %dp", s.Kind, frame.Bounds(), wantHeight)
		}
		color := frame.RGBAAt(100, 100)
		if s.Kind == state.CallStreamCamera && color.R < 230 || s.Kind == state.CallStreamScreen && color.B < 230 {
			t.Fatalf("wrong source %v: %v", s, color)
		}
	}
	// A late VP8-only subscriber forces the existing receiver to change decoder on the same track.
	sender.video.Lock()
	capture := sender.video.local[state.CallStreamCamera]
	sender.video.Unlock()
	capture.fallback(videoVP8)
	green := bgraFrame{make([]byte, 960*540*4), 960, 540, 960 * 4}
	for i := 1; i < len(green.pixels); i += 4 {
		green.pixels[i] = 255
	}
	waitFor(t, "VP8 on existing camera", func() bool {
		capture.offer(green)
		receiver.video.Lock()
		defer receiver.video.Unlock()
		for _, f := range receiver.video.feeds {
			if f.Kind == state.CallStreamCamera {
				return f.track.Codec().MimeType == webrtc.MimeTypeVP8 && f.frame != nil && f.frame.RGBAAt(20, 20).G > 220
			}
		}
		return false
	})
	screen()
	waitFor(t, "screen stop", func() bool {
		streams := receiver.ctl.State().Streams
		return len(streams) == 1 && streams[0].Kind == state.CallStreamCamera
	})
	camera()
	waitFor(t, "camera stop", func() bool { return !receiver.ctl.State().HasVideoStreams() })
}
