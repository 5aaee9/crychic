// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/state"
	"errors"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4/pkg/media"
	"github.com/thesyncim/govpx"
	"sync/atomic"
	"time"
)

const videoFPS = 15

type videoCapture struct {
	kind   state.CallStreamKind
	ctx    context.Context
	cancel context.CancelFunc
	frames chan bgraFrame
	force  atomic.Bool
	ready  bool
}

func (v *videoCapture) offer(f bgraFrame) {
	select {
	case <-v.frames:
	default:
	}
	select {
	case v.frames <- f:
	default:
	}
}
func (v *videoCapture) feedback(p rtcp.Packet) {
	switch p.(type) {
	case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
		v.force.Store(true)
	}
}

// ToggleVideo is called from the engine thread so the native picker is opened
// by the user's action. Capture belongs to the call, not to a transient tile.
func (c *Controller) ToggleVideo(kind state.CallStreamKind, failed func()) {
	k := c.current()
	if k == nil || (kind != state.CallStreamCamera && kind != state.CallStreamScreen) {
		return
	}
	k.video.Lock()
	if old := k.video.local[kind]; old != nil {
		old.cancel()
		k.video.Unlock()
		return
	}
	if c.State().Phase != state.CallConnected || k.ctx.Err() != nil {
		k.video.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(k.ctx)
	v := &videoCapture{kind: kind, ctx: ctx, cancel: cancel, frames: make(chan bgraFrame, 1)}
	k.video.local[kind] = v
	k.captureStateLocked()
	k.video.Unlock()
	k.audioMu.Lock()
	cx := k.cx
	k.audioMu.Unlock()
	done := func(err error) {
		if err != nil && !errors.Is(err, screencapture.ErrCancelled) && ctx.Err() == nil {
			k.log().Warn().Err(err).Msg("Video capture stopped")
			failed()
		}
		cancel()
	}
	var stop func()
	if kind == state.CallStreamScreen {
		stop = screencapture.PickFrames(cx, screencapture.PickOptions{FPS: videoFPS, Cursor: true}, func(f screencapture.Frame) { v.offer(bgraFrame{f.Pixels, f.Width, f.Height, f.Stride}) }, done)
	} else {
		stop = camera.Frames(cx, camera.Options{Width: 960, Height: 540, FPS: videoFPS, Format: camera.FormatBGRA}, func(f camera.Frame) {
			if f.Format == camera.FormatBGRA {
				v.offer(bgraFrame{f.Data, f.Width, f.Height, f.Stride})
			}
		}, done)
	}
	context.AfterFunc(ctx, func() { cx.Post(stop) })
	go func() {
		err := k.sendVideo(v)
		if err != nil && ctx.Err() == nil {
			k.log().Warn().Err(err).Msg("Cannot publish video")
			cx.Post(func() {
				if c.current() == k {
					failed()
				}
			})
		}
		cancel()
		k.video.Lock()
		k.video.local[kind] = nil
		k.captureStateLocked()
		k.video.Unlock()
	}()
}
func (k *call) captureStateLocked() {
	cam, screen := k.video.local[state.CallStreamCamera], k.video.local[state.CallStreamScreen]
	cameraOn, sharing := cam != nil && cam.ready, screen != nil && screen.ready
	k.ctl.update(func(st *state.ActiveCall) {
		if k.ctl.call != k {
			return
		}
		st.CameraOn = cameraOn
		st.ScreenSharing = sharing
		st.CameraPending = cam != nil && !cameraOn
		st.ScreenPending = screen != nil && !sharing
	})
	if active := cameraOn || sharing; k.video.active != active {
		k.video.active = active
		go k.updateIntent()
	}
}
func (k *call) updateIntent() {
	k.video.intent.Lock()
	defer k.video.intent.Unlock()
	k.video.Lock()
	active := k.video.active
	k.video.Unlock()
	ctx, cancel := context.WithTimeout(k.ctx, 5*time.Second)
	defer cancel()
	if err := k.session.SetVideoIntent(ctx, active); err != nil && ctx.Err() == nil {
		k.log().Warn().Err(err).Msg("Cannot announce video intent")
	}
}
func videoCapabilities(cx *core.Scope) state.CallCapabilities {
	return state.CallCapabilities{Audio: true, Video: camera.Supported(cx), ScreenShare: screencapture.Supported(cx)}
}

type videoPublication struct {
	conn  *sfuConn
	track *lksdk.LocalTrack
	sid   string
}

func (p *videoPublication) close() {
	if p != nil {
		_ = p.track.Close()
		_ = p.conn.room.LocalParticipant.UnpublishTrack(p.sid)
	}
}
func (k *call) publishVideo(conn *sfuConn, v *videoCapture, w, h int) (*videoPublication, error) {
	opt := lksdk.TrackPublicationOptions{Source: livekit.TrackSource_CAMERA, Name: "camera", VideoWidth: w, VideoHeight: h}
	if v.kind == state.CallStreamScreen {
		opt.Source = livekit.TrackSource_SCREEN_SHARE
		opt.Name = "screen"
	}
	opts := []lksdk.LocalTrackOptions{lksdk.WithRTCPHandler(v.feedback)}
	if k.encrypted {
		enc, err := e2ee.NewGCMFrameEncryptor(&k.own, sealVP8)
		if err != nil {
			return nil, err
		}
		opts = append(opts, lksdk.WithFrameEncryptor(enc))
		opt.Encryption = livekit.Encryption_GCM
	}
	track, err := lksdk.NewLocalSampleTrack(vp8Capability, opts...)
	if err != nil {
		return nil, err
	}
	pub, err := conn.room.LocalParticipant.PublishTrack(track, &opt)
	if err != nil {
		_ = track.Close()
		return nil, err
	}
	return &videoPublication{conn, track, pub.SID()}, nil
}
func (k *call) sendVideo(v *videoCapture) error {
	feed := &videoFeed{CallStream: state.CallStream{MemberID: k.session.MemberID, Kind: v.kind, Encrypted: k.encrypted}}
	defer k.removeVideo(func(f *videoFeed) bool { return f == feed })
	var pub *videoPublication
	var enc *govpx.VP8Encoder
	defer func() {
		if enc != nil {
			enc.Close()
		}
		pub.close()
	}()
	var src govpx.Image
	var raw bgraFrame
	var last time.Time
	var pts uint64
	packet := make([]byte, 2<<20)
	tick := time.NewTicker(time.Second / videoFPS)
	defer tick.Stop()
	for {
		select {
		case <-v.ctx.Done():
			return nil
		case now := <-tick.C:
			k.mu.Lock()
			conn := k.publish
			k.mu.Unlock()
			if pub != nil && pub.conn != conn {
				pub.close()
				pub = nil
			}
			select {
			case raw = <-v.frames:
			default:
				if raw.pixels == nil || (!v.force.Load() && now.Sub(last) < time.Second && (conn == nil || pub != nil)) {
					continue
				}
			}
			w, h := raw.size()
			if w < 2 || h < 2 {
				return errors.New("empty video frame")
			}
			if enc == nil || src.Width != w || src.Height != h {
				if enc != nil {
					enc.Close()
				}
				var err error
				enc, err = newVideoEncoder(w, h, videoFPS)
				if err != nil {
					return err
				}
				src = newI420(w, h)
				pts = 0
			}
			if err := raw.convert(src); err != nil {
				return err
			}
			if pub == nil && conn != nil {
				var err error
				pub, err = k.publishVideo(conn, v, w, h)
				if err != nil {
					return err
				}
				v.force.Store(true)
			}
			if v.ctx.Err() != nil {
				return nil
			}
			if pub == nil && k.mesh == nil {
				continue
			}
			if !v.ready {
				if k.mesh != nil {
					k.mesh.setVideo(v.kind, v)
					defer k.mesh.setVideo(v.kind, nil)
				}
				k.addVideo(feed)
				k.video.Lock()
				v.ready = true
				k.captureStateLocked()
				k.video.Unlock()
			}
			if v.force.Swap(false) || pts%(videoFPS*3) == 0 {
				enc.ForceKeyFrame()
			}
			result, err := enc.EncodeInto(packet, src, pts, 1, 0)
			pts++
			if err != nil {
				return err
			}
			if result.Dropped {
				continue
			}
			if v.ctx.Err() != nil {
				return nil
			}
			duration := now.Sub(last)
			if last.IsZero() {
				duration = time.Second / videoFPS
			}
			last = now
			sample := media.Sample{Data: result.Data, Duration: duration}
			if pub != nil {
				if err := pub.track.WriteSample(sample, nil); err != nil {
					return err
				}
			}
			if k.mesh != nil {
				if err := k.mesh.video[v.kind].track.WriteSample(sample); err != nil {
					k.log().Warn().Err(err).Msg("Failed to send mesh video")
				}
			}
			k.showFrame(feed, rgbaFrame(src))
		}
	}
}
