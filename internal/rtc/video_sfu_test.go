// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"bytes"
	"crychic/internal/matrix/calls"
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
	"strings"
	"testing"
	"time"
)

func checkVP9Tracks(t *testing.T, k *call) {
	t.Helper()
	k.video.Lock()
	defer k.video.Unlock()
	if len(k.video.feeds) != 2 {
		t.Fatal("missing tracks")
	}
	for _, f := range k.video.feeds {
		if got := f.track.Codec().MimeType; got != webrtc.MimeTypeVP9 {
			t.Errorf("got %s, want VP9", got)
		}
	}
}

// Opt in with a loopback LiveKit development instance on port 17880.
func TestLiveKitVideo(t *testing.T) {
	if os.Getenv("CRYCHIC_TEST_LOCAL_LIVEKIT") != "1" {
		t.Skip("requires local LiveKit")
	}
	for _, scenario := range []string{"clear", "encrypted", "vp8-only", "late-vp8", "vp9-clear", "vp9-encrypted", "vp9-vp8-only", "vp9-late-vp8"} {
		t.Run(scenario, func(t *testing.T) {
			scenario, vp9 := strings.CutPrefix(scenario, "vp9-")
			encrypted := scenario == "encrypted"
			const url = "ws://127.0.0.1:17880"
			room := fmt.Sprintf("video-%d", time.Now().UnixNano())
			app, sender := captureTestCall(t)
			sender.testVP9 = vp9
			sender.encrypted = encrypted
			c := NewController(zerolog.Nop())
			r := &call{ctx: t.Context(), ctl: c, session: &calls.CallSession{}, encrypted: encrypted, members: map[string]calls.CallMember{"a": {MemberID: "a", SFU: calls.CallSFU{URL: url}}}, rings: map[string]*keyRing{"a": {}}}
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
			} else if vp9 {
				checkVP9Tracks(t, r)
				pubs := sender.publish.room.LocalParticipant.TrackPublications()
				if len(pubs) != 2 {
					t.Fatalf("got %d publications", len(pubs))
				}
				for _, pub := range pubs {
					codecs := pub.TrackInfo().GetCodecs()
					if len(codecs) == 0 || !strings.EqualFold(codecs[0].MimeType, webrtc.MimeTypeVP9) || codecs[0].VideoLayerMode != livekit.VideoLayer_ONE_SPATIAL_LAYER_PER_STREAM {
						t.Fatalf("unexpected VP9 layers: %v", codecs)
					}
					if encrypted && len(codecs) != 1 || !encrypted && (len(codecs) != 2 || !strings.EqualFold(codecs[1].MimeType, webrtc.MimeTypeVP8)) {
						t.Fatalf("unexpected backup: %v", codecs)
					}
				}
			} else {
				checkHardwareTracks(t, r)
			}
			if scenario == "late-vp8" {
				lateCtl := NewController(zerolog.Nop())
				late := &call{ctx: t.Context(), ctl: lateCtl, session: &calls.CallSession{}, members: map[string]calls.CallMember{"a": {MemberID: "a", SFU: calls.CallSFU{URL: url}}}}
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
