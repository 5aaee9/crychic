// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"bytes"
	"context"
	"crychic/internal/matrix/calls"
	"crychic/internal/matrix/rtcwire"
	"crychic/internal/state"
	"encoding/json/v2"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestMeshVideoAndScreen(t *testing.T) {
	t.Run("default", func(t *testing.T) { testMeshVideo(t, false) })
	t.Run("vp9", func(t *testing.T) { testMeshVideo(t, true) })
}
func testMeshVideo(t *testing.T, vp9 bool) {
	n := &meshNet{meshes: map[string]*mesh{}, sent: map[rtcwire.MeshKind]int{}}
	a, b := newMeshTestPeer(t, n, "a"), newMeshTestPeer(t, n, "b")
	local := func(id string, m *mesh, log zerolog.Logger) *call {
		c := NewController(log)
		k := &call{ctx: t.Context(), mesh: m, ctl: c, session: &calls.CallSession{MemberID: id, FullMesh: true}, members: map[string]calls.CallMember{meshIdentity("a"): {MemberID: "a"}}}
		c.call = k
		return k
	}
	var recvLogs syncLogBuffer
	sender, receiver := local("a", a.m, zerolog.Nop()), local("b", b.m, zerolog.New(&recvLogs))
	sender.testVP9 = vp9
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
		v := &videoCapture{options: options, kind: kind, ctx: ctx, cancel: cancel, frames: make(chan videoFrame, 1)}
		sender.video.Lock()
		sender.video.local[kind] = v
		sender.video.Unlock()
		const w, h = 960, 540
		f := newBGRAFrame(make([]byte, w*h*4), w, h, w*4)
		for i := channel; i < len(f.bgra.Pix); i += 4 {
			f.bgra.Pix[i] = 255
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
	var subscribed, decoded int
	for line := range strings.SplitSeq(strings.TrimSpace(recvLogs.String()), "\n") {
		var entry struct {
			Message   string `json:"message"`
			Encrypted *bool  `json:"encrypted"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("parse log %q: %v", line, err)
		}
		switch entry.Message {
		case "Video track subscribed":
			subscribed++
		case "First video frame decoded":
			decoded++
		default:
			continue
		}
		if entry.Encrypted == nil || !*entry.Encrypted {
			t.Fatalf("%s logged encrypted=%v, want true: %s", entry.Message, entry.Encrypted, line)
		}
	}
	if subscribed < 2 || decoded < 2 {
		t.Fatalf("got subscribed=%d decoded=%d, want >=2 each", subscribed, decoded)
	}
	if vp9 {
		checkVP9Tracks(t, receiver)
	} else {
		checkHardwareTracks(t, receiver)
	}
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
		if !matchesDecodedDimension(frame.Bounds().Dy(), wantHeight) {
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
	green := newBGRAFrame(make([]byte, 960*540*4), 960, 540, 960*4)
	for i := 1; i < len(green.bgra.Pix); i += 4 {
		green.bgra.Pix[i] = 255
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
