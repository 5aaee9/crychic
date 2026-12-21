// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"github.com/pion/webrtc/v4"
	"github.com/thesyncim/govpx"
	"image"

	"crychic/internal/mediacodec/pixel"
)

var vp8Capability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}}

// Keep capture memory off the renderer. The encoder reads I420 and the UI owns
// an immutable RGBA snapshot, never the decoder's reusable plane storage.
type bgraFrame struct {
	pixels       []byte
	w, h, stride int
}

// bgra returns f as the pixel package's frame.
func (f bgraFrame) bgra() pixel.BGRA {
	return pixel.BGRA{Pix: f.pixels, Width: f.w, Height: f.h, Stride: f.stride}
}

func (f bgraFrame) size(maxEdge int) (int, int) {
	return pixel.FitEven(f.w, f.h, maxEdge)
}

func newI420(w, h int) govpx.Image {
	p := pixel.NewI420(w, h)
	return govpx.Image{Width: p.Width, Height: p.Height, Y: p.Y, U: p.U, V: p.V, YStride: p.YStride, UStride: p.UStride, VStride: p.VStride}
}

// i420 views img's planes as the pixel package's frame, without copying.
func i420(img govpx.Image) pixel.I420 {
	return pixel.I420{Width: img.Width, Height: img.Height, Y: img.Y, U: img.U, V: img.V, YStride: img.YStride, UStride: img.UStride, VStride: img.VStride}
}

func (f bgraFrame) validate() error {
	if f.w < 2 || f.h < 2 || f.w > 32768 || f.h > 32768 || f.stride < 4*f.w || f.stride > len(f.pixels)/f.h {
		return errors.New("invalid BGRA capture")
	}
	return nil
}

func (f bgraFrame) convert(dst govpx.Image) error {
	if err := f.validate(); err != nil {
		return err
	}
	f.bgra().ToI420(i420(dst))
	return nil
}

func rgbaFrame(f govpx.Image) *image.RGBA {
	return i420(f).RGBA()
}

func newVideoEncoder(w, h, fps int) (*govpx.VP8Encoder, error) {
	return govpx.NewVP8Encoder(govpx.EncoderOptions{Width: w, Height: h, FPS: fps, RateControlMode: govpx.RateControlCBR, TargetBitrateKbps: videoKbps(w, h, fps), Deadline: govpx.DeadlineRealtime, CpuUsed: -8})
}
