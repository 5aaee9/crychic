// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"crychic/internal/mediacodec/pixel"
	"crychic/internal/state"
	"errors"
	"github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/livekit/server-sdk-go/v2/e2ee"
	"github.com/nsgo-dev/nsgo/camera"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/screencapture"
	"github.com/pion/rtcp"
	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"
	"github.com/pion/webrtc/v4/pkg/media"
	"sync"
	"sync/atomic"
	"time"
)

type VideoOptions struct {
	Device      string
	Height, FPS int
	Audio       bool
}

func (o VideoOptions) maxEdge() int { return max(o.Height, 0) * 16 / 9 }

func (o VideoOptions) CameraOptions() camera.Options {
	return camera.Options{Device: camera.DeviceID(o.Device), Width: o.maxEdge(), Height: o.Height, FPS: o.FPS, Format: camera.FormatNV12}
}

type videoCapture struct {
	options        VideoOptions
	kind           state.CallStreamKind
	ctx            context.Context
	cancel         context.CancelFunc
	frames         chan videoFrame
	done           chan struct{}
	stopOnce       sync.Once
	stopFn         func()
	codec, minimum atomic.Uint32
	loss           atomic.Uint32
	force          atomic.Bool
	ready          bool
}

func (v *videoCapture) stopCapture() {
	v.stopOnce.Do(func() {
		if v.stopFn != nil {
			v.stopFn()
		}
	})
}

// A shared mesh encoder can only move towards a codec all peers accept.
func (v *videoCapture) fallback(next videoCodec) {
	for old := v.minimum.Load(); old < uint32(next); old = v.minimum.Load() {
		if v.minimum.CompareAndSwap(old, uint32(next)) {
			v.force.Store(true)
			return
		}
	}
}
func (v *videoCapture) offer(f videoFrame) {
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
	switch p := p.(type) {
	case *rtcp.ReceiverReport:
		// A mesh stream shares a single encode. Keep the worst report in each window.
		for _, report := range p.Reports {
			loss := uint32(report.FractionLost) + 1
			for old := v.loss.Load(); old < loss && !v.loss.CompareAndSwap(old, loss); old = v.loss.Load() {
			}
		}
	case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
		v.force.Store(true)
	}
}

// StopVideo cancels active local camera or screen capture without starting one.
func (c *Controller) StopVideo(kind state.CallStreamKind) {
	k := c.current()
	if k == nil || (kind != state.CallStreamCamera && kind != state.CallStreamScreen) {
		return
	}
	k.video.Lock()
	if old := k.video.local[kind]; old != nil {
		old.cancel()
	}
	k.video.Unlock()
}

// ToggleVideo is called from the engine thread so the native picker is opened
// by the user's action. Capture belongs to the call, not to a transient tile.
func (c *Controller) ToggleVideo(kind state.CallStreamKind, options VideoOptions, failed func()) {
	k := c.current()
	if k == nil || (kind != state.CallStreamCamera && kind != state.CallStreamScreen) {
		return
	}
	k.video.Lock()
	if old := k.video.local[kind]; old != nil {
		old.cancel()
		k.video.Unlock()
		old.stopCapture()
		return
	}
	if c.State().Phase != state.CallConnected || k.ctx.Err() != nil {
		k.video.Unlock()
		return
	}
	v := k.registerCaptureLocked(kind, options)
	k.video.Unlock()
	k.startVideo(v, nil, failed)
}

// SetCamera restarts an active local camera stream with updated options.
// It is called from the engine thread and does nothing when the camera is off
// or its options are unchanged.
func (c *Controller) SetCamera(options VideoOptions, failed func()) {
	k := c.current()
	if k == nil {
		return
	}
	k.video.Lock()
	old := k.video.local[state.CallStreamCamera]
	if old == nil || old.options == options || c.State().Phase != state.CallConnected || k.ctx.Err() != nil {
		k.video.Unlock()
		return
	}
	v := k.registerCaptureLocked(state.CallStreamCamera, options)
	k.video.Unlock()
	old.cancel()
	old.stopCapture()
	k.startVideo(v, old, failed)
}

func (k *call) registerCaptureLocked(kind state.CallStreamKind, options VideoOptions) *videoCapture {
	ctx, cancel := context.WithCancel(k.ctx)
	v := &videoCapture{
		options: options,
		kind:    kind,
		ctx:     ctx,
		cancel:  cancel,
		frames:  make(chan videoFrame, 1),
		done:    make(chan struct{}),
	}
	k.video.local[kind] = v
	k.captureStateLocked()
	return v
}

func (k *call) startVideo(v, prev *videoCapture, failed func()) {
	c := k.ctl
	kind, options, ctx, cancel := v.kind, v.options, v.ctx, v.cancel
	k.audioMu.Lock()
	cx := k.cx
	k.audioMu.Unlock()
	var restore *string
	done := func(err error) {
		if restore != nil && (errors.Is(err, screencapture.ErrDenied) || errors.Is(err, screencapture.ErrCancelled)) {
			c.screenRestoreToken.CompareAndSwap(restore, nil)
		}
		if err != nil && !errors.Is(err, screencapture.ErrCancelled) && ctx.Err() == nil {
			k.log().Warn().Err(err).Msg("Video capture stopped")
			if failed != nil {
				failed()
			}
		}
		cancel()
	}
	var (
		stop        func()
		screenAudio *screenAudioPublisher
	)
	// Bind capture cleanup to k.cx (the call's root scope) rather than whichever
	// transient UI owner (e.g. a camera menu popover or button) handled the click.
	start := func() {
		if kind == state.CallStreamScreen {
			var audioCB func(screencapture.AudioFrame)
			if options.Audio {
				if pub, err := newScreenAudioPublisher(k, ctx); err != nil {
					k.log().Warn().Err(err).Msg("Cannot open screen share audio encoder")
				} else {
					screenAudio = pub
					audioCB = pub.onFrame
				}
			}
			maxEdge := options.maxEdge()
			restore = c.screenRestoreToken.Load()
			var restoreToken string
			if restore != nil {
				restoreToken = *restore
			}
			stop = screencapture.PickStream(cx, screencapture.PickOptions{
				MaxWidth: maxEdge, MaxHeight: maxEdge, FPS: options.FPS,
				Cursor: true, ExcludeSelf: true, Audio: screenAudio != nil,
				Persist: screencapture.PersistApplication, RestoreToken: restoreToken,
				OnRestoreToken: func(tok string) { c.screenRestoreToken.Store(&tok) },
			}, func(f screencapture.Frame) { v.offer(newBGRAFrame(f.Pixels, f.Width, f.Height, f.Stride)) }, audioCB, done)
		} else {
			stop = camera.Frames(cx, options.CameraOptions(), func(f camera.Frame) {
				// FIXME: f.Mirrored is ignored because nsgo's Android, Linux, Windows, and
				// Web backends set it from FacingFront even though raw capture buffers are
				// un-mirrored (Apple reports AVCaptureConnection.isVideoMirrored). Re-check
				// whether nsgo still does that before honoring f.Mirrored here.
				switch f.Format {
				case camera.FormatNV12:
					if len(f.Planes) < 2 {
						return
					}
					yPlane, uvPlane := f.PlaneBytes(0), f.PlaneBytes(1)
					if yPlane == nil || uvPlane == nil {
						return
					}
					nv := pixel.NV12{
						Width:    f.Width,
						Height:   f.Height,
						Y:        yPlane,
						UV:       uvPlane,
						YStride:  f.Planes[0].Stride,
						UVStride: f.Planes[1].Stride,
					}.Orient(f.Rotation, false)
					v.offer(newNV12Frame(nv))
				case camera.FormatBGRA:
					data, w, h, stride := pixel.Orient32(f.Data, f.Width, f.Height, f.Stride, f.Rotation, false)
					v.offer(newBGRAFrame(data, w, h, stride))
				}
			}, done)
		}
	}
	if cx != nil {
		cx.Run(start)
	} else {
		start()
	}
	v.stopFn = stop
	context.AfterFunc(ctx, func() { cx.Post(v.stopCapture) })
	go func() {
		defer close(v.done)
		if prev != nil {
			select {
			case <-prev.done:
			case <-ctx.Done():
			}
		}
		if ctx.Err() == nil {
			err := k.sendVideo(v)
			if err != nil && ctx.Err() == nil {
				k.log().Warn().Err(err).Msg("Cannot publish video")
				cx.Post(func() {
					if c.current() == k && failed != nil {
						failed()
					}
				})
			}
		}
		cancel()
		screenAudio.close()
		k.video.Lock()
		if k.video.local[kind] == v {
			k.video.local[kind] = nil
			k.captureStateLocked()
		}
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
	return state.CallCapabilities{
		Audio:       true,
		Video:       camera.Supported(cx),
		ScreenShare: screencapture.Supported(cx),
		ScreenAudio: screencapture.AudioSupported(cx),
	}
}

func sfuCodecs(encrypted bool, available [len(videoFormats)]bool) lksdk.ConnectOption {
	codecs := []livekit.Codec{{Mime: opusCapability.MimeType}, {Mime: vp8Capability.MimeType}}
	for i, ok := range available {
		c := videoCodec(i)
		if !ok || c == videoVP8 || encrypted && c == videoAV1 {
			continue
		}
		capability := videoFormats[c].capability
		codecs = append(codecs, livekit.Codec{Mime: capability.MimeType, FmtpLine: capability.SDPFmtpLine})
	}
	return lksdk.WithCodecs(codecs)
}

type videoPublication struct {
	conn          *sfuConn
	track, backup *lksdk.LocalTrack
	sid           string
	vp9           *e2ee.GCMFrameEncryptor
	packetizer    rtp.Packetizer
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
	format := videoCodec(v.codec.Load())
	codec := videoFormats[format].capability
	pubVideo := &videoPublication{conn: conn}
	if k.encrypted {
		seal := sealVP8
		switch format {
		case videoH264:
			seal = e2ee.EncryptGCMH264SampleCustomCipher
		case videoHEVC:
			seal = e2ee.EncryptGCMH265SampleCustomCipher
		case videoVP9:
			seal = sealVP9
		case videoVP8:
		default:
			return nil, errors.New("unsupported encrypted video codec")
		}
		enc, err := e2ee.NewGCMFrameEncryptor(&k.own, seal)
		if err != nil {
			return nil, err
		}
		if format == videoVP9 {
			pubVideo.vp9 = enc
			pubVideo.packetizer = rtp.NewPacketizerWithOptions(1200, &codecs.VP9Payloader{}, rtp.NewRandomSequencer(), 90000)
		} else {
			opts = append(opts, lksdk.WithFrameEncryptor(enc))
		}
		opt.Encryption = livekit.Encryption_GCM
	}
	track, err := lksdk.NewLocalSampleTrack(codec, opts...)
	if err != nil {
		return nil, err
	}
	var backup *lksdk.LocalTrack
	var publishOpts []lksdk.LocalTrackPublishOption
	if !k.encrypted && format != videoVP8 {
		backup, err = lksdk.NewLocalSampleTrack(vp8Capability, opts...)
		if err != nil {
			_ = track.Close()
			return nil, err
		}
		// Regression lets every subscriber follow the same encoder when a peer needs VP8.
		opt.BackupCodecPolicy = livekit.BackupCodecPolicy_REGRESSION
		backup.OnBind(func() { v.force.Store(true) })
		publishOpts = append(publishOpts, lksdk.WithBackupCodec(backup))
	}
	pub, err := conn.room.LocalParticipant.PublishTrack(track, &opt, publishOpts...)
	if err != nil {
		if backup != nil {
			_ = backup.Close()
		}
		_ = track.Close()
		return nil, err
	}
	pubVideo.track, pubVideo.backup, pubVideo.sid = track, backup, pub.SID()
	return pubVideo, nil
}
func (p *videoPublication) writeSample(sample media.Sample) error {
	if p.vp9 == nil {
		return p.track.WriteSample(sample, nil)
	}
	sealed, err := p.vp9.EncryptFrame(sample.Data)
	if err != nil {
		return err
	}
	packets, err := packetizeEncryptedVP9(p.packetizer, sample, sealed)
	if err != nil {
		return err
	}
	for _, pkt := range packets {
		if err := p.track.WriteRTP(pkt, nil); err != nil {
			return err
		}
	}
	return nil
}

// Pion reads the uncompressed VP9 header to build the RTP descriptor. LiveKit's
// WriteSample encrypts that header first, so build descriptors before replacing
// the padded frame with the equal-length ciphertext and LiveKit trailer.
func packetizeEncryptedVP9(packetizer rtp.Packetizer, sample media.Sample, sealed []byte) ([]*rtp.Packet, error) {
	padded := make([]byte, len(sealed))
	copy(padded, sample.Data)
	packets := packetizer.Packetize(padded, uint32(sample.Duration.Seconds()*90000))
	for _, pkt := range packets {
		var desc codecs.VP9Packet
		payload, err := desc.Unmarshal(pkt.Payload)
		if err != nil {
			return nil, err
		}
		n := copy(payload, sealed)
		sealed = sealed[n:]
	}
	if len(sealed) != 0 {
		return nil, errShortVPX
	}
	return packets, nil
}
func (k *call) sendVideo(v *videoCapture) error {
	feed := &videoFeed{CallStream: state.CallStream{MemberID: k.session.MemberID, Kind: v.kind, Encrypted: k.encrypted}}
	defer k.removeVideo(func(f *videoFeed) bool { return f == feed })
	var pub *videoPublication
	var enc *videoEncoder
	defer func() {
		if enc != nil {
			enc.Close()
		}
		pub.close()
	}()

	var raw videoFrame
	var last, rateCheck time.Time
	var kbps, ceiling int
	var pts uint64

	fps := v.options.FPS
	interval := time.Second / time.Duration(fps)
	tick := time.NewTicker(interval)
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
				if raw.empty() || (!v.force.Load() && now.Sub(last) < time.Second && (conn == nil || pub != nil)) {
					continue
				}
			}
			w, h := raw.size(v.options.maxEdge())
			if err := raw.validate(); err != nil {
				return err
			}
			if !validVideoSize(w, h) {
				return errors.New("invalid video dimensions")
			}
			resized := enc == nil || enc.w != w || enc.h != h
			useBackup := pub != nil && pub.backup != nil && pub.backup.IsBound()
			if useBackup {
				v.fallback(videoVP8)
			}
			if resized || v.codec.Load() < v.minimum.Load() {
				if enc != nil {
					enc.Close()
					enc = nil
				}
				if useBackup && !resized {
					pub.track = pub.backup
					pub.backup = nil
				} else {
					pub.close()
					pub = nil
				}
				ceiling = videoKbps(w, h, fps)
				kbps = ceiling
				rateCheck = now
				v.loss.Store(0)
				var err error
				enc, err = k.openVideoEncoder(v, w, h, fps, kbps)
				if err != nil {
					return err
				}
				k.log().Info().Interface("backend", enc.Backend()).Str("codec", videoFormats[enc.codec].capability.MimeType).Msg("Video encoder opened")
				v.codec.Store(uint32(enc.codec))
				if v.ready && k.mesh != nil {
					k.mesh.setVideo(v.kind, v)
				}
				pts = 0
			}
			if now.Sub(rateCheck) >= 3*time.Second {
				rateCheck = now
				if next := v.nextVideoRate(kbps, ceiling); next != kbps {
					if err := enc.SetBitRate(next * 1000); err != nil {
						k.log().Warn().Err(err).Msg("Cannot change video bitrate")
					} else {
						kbps = next
						v.force.Store(true)
					}
				}
			}
			key := v.force.Swap(false) || pts%uint64(fps*3) == 0 || pub == nil && conn != nil
			data, err := enc.encode(raw, key)
			if err != nil {
				if v.ctx.Err() != nil {
					return nil
				}
				if enc.codec == videoVP8 {
					return err
				}
				k.log().Warn().Err(err).Msg("Video encoding failed, trying next codec")
				v.fallback(enc.codec + 1)
				continue
			}
			pts++
			if len(data) == 0 {
				continue
			}
			if pub == nil && conn != nil {
				var err error
				pub, err = k.publishVideo(conn, v, w, h)
				if err != nil && enc.codec != videoVP8 {
					v.fallback(enc.codec + 1)
					continue
				}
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
			if v.ctx.Err() != nil {
				return nil
			}
			duration := now.Sub(last)
			if last.IsZero() {
				duration = interval
			}
			last = now
			sample := media.Sample{Data: data, Duration: duration}
			if pub != nil {
				if err := pub.writeSample(sample); err != nil {
					return err
				}
			}
			if k.mesh != nil {
				if err := k.mesh.video[v.kind].writeSample(videoCodec(v.codec.Load()), sample); err != nil {
					k.log().Warn().Err(err).Msg("Failed to send mesh video")
				}
			}
			k.showFrame(feed, raw.preview())
		}
	}
}

func (k *call) openVideoEncoder(v *videoCapture, w, h, fps, kbps int) (*videoEncoder, error) {
	if k.testVP9 && videoCodec(v.minimum.Load()) <= videoVP9 {
		return openEncoder(videoVP9, w, h, fps, kbps, false)
	}
	for format := videoCodec(v.minimum.Load()); format < videoVP8; format++ {
		// LiveKit FrameCryptor rejects AV1 and encrypted tracks cannot offer a backup codec.
		if !decodableVideo()[format] || k.mesh == nil && k.encrypted && format == videoAV1 {
			continue
		}
		enc, err := newVideoEncoder(format, w, h, fps, kbps)
		if err == nil {
			return enc, nil
		}
		k.log().Debug().Err(err).Str("codec", videoFormats[format].capability.MimeType).Msg("Video encoder unavailable")
	}
	return newVideoEncoder(videoVP8, w, h, fps, kbps)
}
