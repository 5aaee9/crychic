// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"bytes"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"fmt"
	"github.com/livekit/protocol/auth"
	"github.com/livekit/protocol/livekit"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
	"github.com/rs/zerolog"
	"os"
	"testing"
	"time"
)

// Opt in with a loopback LiveKit development instance on port 17880.
func TestLiveKitVideo(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_LOCAL_LIVEKIT") != "1" {
		t.Skip("requires local LiveKit")
	}
	for _, scenario := range []string{"clear", "encrypted", "vp8-only", "late-vp8"} {
		t.Run(scenario, func(t *testing.T) {
			encrypted := scenario == "encrypted"
			const url = "ws://127.0.0.1:17880"
			room := fmt.Sprintf("video-%d", time.Now().UnixNano())
			app, sender := captureTestCall(t)
			sender.encrypted = encrypted
			c := NewController(zerolog.Nop())
			r := &call{ctx: t.Context(), ctl: c, session: &matrix.CallSession{}, encrypted: encrypted, members: map[string]matrix.CallMember{"a": {MemberID: "a", SFU: matrix.CallSFU{URL: url}}}, rings: map[string]*keyRing{"a": {}}}
			c.call = r
			for _, ring := range []*keyRing{&sender.own, r.rings["a"]} {
				ring.keys[0] = bytes.Repeat([]byte{5}, 16)
			}
			join := func(id string, k *call) *sfuConn {
				token, err := auth.NewAccessToken("devkey", "secret").SetIdentity(id).SetVideoGrant(&auth.VideoGrant{RoomJoin: true, Room: room}).ToJWT()
				if err != nil {
					t.Fatal(err)
				}
				available := decodableVideo()
				if scenario == "vp8-only" && id == "b" || id == "late" {
					available = [len(videoFormats)]bool{videoVP8: true}
				}
				conn, err := connectSFU(t.Context(), url, url, token, sfuEvents{video: k.sfuVideo, muteVideo: k.muteVideo, trackUnsubscribed: k.trackUnsubscribed, participantsSeen: func() {}, quality: func(livekit.ConnectionQuality) {}, disconnected: func(*sfuConn) {}, reconnecting: func(bool) {}}, sfuCodecs(encrypted, available))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(conn.room.Disconnect)
				return conn
			}
			r.conns = map[string]*sfuConn{url: join("b", r)}
			sender.publish = join("a", sender)
			defer sender.cancel()
			failed := func() { t.Error("capture or publish failed") }
			sender.ctl.ToggleVideo(state.CallStreamCamera, VideoOptions{Height: 540, FPS: 15}, failed)
			sender.ctl.ToggleVideo(state.CallStreamScreen, VideoOptions{Height: 720, FPS: 15}, failed)
			app.Settle()
			const w, h = 960, 540
			pixels := make([]byte, w*h*4)
			for i := 2; i < len(pixels); i += 4 {
				pixels[i] = 255
			}
			waitFor(t, "two remote tracks", func() bool {
				app.Settle()
				app.EmitCameraFrame(camera.Frame{Format: camera.FormatBGRA, Width: w, Height: h, Stride: w * 4, Data: pixels})
				app.EmitScreenFrame(screencapture.Frame{Width: w, Height: h, Stride: w * 4, Pixels: pixels})
				return len(c.State().Streams) == 2
			})
			if scenario == "vp8-only" {
				r.video.Lock()
				for _, f := range r.video.feeds {
					if f.track.Codec().MimeType != webrtc.MimeTypeVP8 {
						t.Errorf("expected VP8, got %s", f.track.Codec().MimeType)
					}
				}
				r.video.Unlock()
			} else {
				checkHardwareTracks(t, r)
			}
			if scenario == "late-vp8" {
				lateCtl := NewController(zerolog.Nop())
				late := &call{ctx: t.Context(), ctl: lateCtl, session: &matrix.CallSession{}, members: map[string]matrix.CallMember{"a": {MemberID: "a", SFU: matrix.CallSFU{URL: url}}}}
				lateCtl.call = late
				late.conns = map[string]*sfuConn{url: join("late", late)}
				blue := make([]byte, len(pixels))
				for i := 0; i < len(blue); i += 4 {
					blue[i] = 255
				}
				waitFor(t, "existing and late receivers get blue VP8 frames", func() bool {
					app.Settle()
					app.EmitCameraFrame(camera.Frame{Format: camera.FormatBGRA, Width: w, Height: h, Stride: w * 4, Data: blue})
					app.EmitScreenFrame(screencapture.Frame{Width: w, Height: h, Stride: w * 4, Pixels: blue})
					for _, peer := range []*call{r, late} {
						peer.video.Lock()
						defer peer.video.Unlock()
						if len(peer.video.feeds) != 2 {
							return false
						}
						for _, f := range peer.video.feeds {
							if f.frame == nil || f.frame.RGBAAt(10, 10).B < 220 || f.track.Codec().MimeType != webrtc.MimeTypeVP8 {
								return false
							}
						}
					}
					return true
				})
			}
			if encrypted {
				sender.video.Lock()
				capture := sender.video.local[state.CallStreamCamera]
				sender.video.Unlock()
				r.video.Lock()
				var cameraFeed *videoFeed
				for _, feed := range r.video.feeds {
					if feed.Kind == state.CallStreamCamera {
						cameraFeed = feed
					}
				}
				r.video.Unlock()
				capture.feedback(&rtcp.ReceiverReport{Reports: []rtcp.ReceptionReport{{FractionLost: 40}}})
				waitFor(t, "rate feedback consumed", func() bool { return capture.loss.Load() == 0 })
				blue := make([]byte, len(pixels))
				for i := 0; i < len(blue); i += 4 {
					blue[i] = 255
				}
				waitFor(t, "blue frame on original encrypted track", func() bool {
					app.Settle()
					app.EmitCameraFrame(camera.Frame{Format: camera.FormatBGRA, Width: w, Height: h, Stride: w * 4, Data: blue})
					r.video.Lock()
					defer r.video.Unlock()
					return cameraFeed.frame != nil && cameraFeed.frame.RGBAAt(10, 10).B > 220
				})
			}
			sender.ctl.ToggleVideo(state.CallStreamScreen, VideoOptions{Height: 720, FPS: 15}, failed)
			waitFor(t, "screen removal", func() bool {
				app.Settle()
				s := c.State().Streams
				return len(s) == 1 && s[0].Kind == state.CallStreamCamera && !app.ScreenCapturing()
			})
			sender.cancel()
			waitFor(t, "camera removal", func() bool { app.Settle(); return len(c.State().Streams) == 0 && !app.CameraStreaming() })
		})
	}
}
