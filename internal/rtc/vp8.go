// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"github.com/pion/webrtc/v4"
	"github.com/thesyncim/govpx"
	"image"
)

var vp8Capability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}}

// Keep capture memory off the renderer. The encoder reads I420 and the UI owns
// an immutable RGBA snapshot, never the decoder's reusable plane storage.
type bgraFrame struct {
	pixels       []byte
	w, h, stride int
}

func (f bgraFrame) size(maxEdge int) (int, int) {
	w, h := f.w, f.h
	if m := max(w, h); maxEdge > 0 && m > maxEdge {
		w = w * maxEdge / m
		h = h * maxEdge / m
	}
	return w &^ 1, h &^ 1
}
func newI420(w, h int) govpx.Image {
	return govpx.Image{Width: w, Height: h, Y: make([]byte, w*h), U: make([]byte, w*h/4), V: make([]byte, w*h/4), YStride: w, UStride: w / 2, VStride: w / 2}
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
	for y := 0; y < dst.Height; y++ {
		row := y * f.h / dst.Height * f.stride
		for x := 0; x < dst.Width; x++ {
			i := row + 4*(x*f.w/dst.Width)
			b, g, r := int(f.pixels[i]), int(f.pixels[i+1]), int(f.pixels[i+2])
			dst.Y[y*dst.YStride+x] = byte(16 + ((66*r + 129*g + 25*b + 128) >> 8))
			if (x|y)&1 == 0 {
				j := (y/2)*dst.UStride + x/2
				dst.U[j] = byte(128 + ((-38*r - 74*g + 112*b + 128) >> 8))
				dst.V[j] = byte(128 + ((112*r - 94*g - 18*b + 128) >> 8))
			}
		}
	}
	return nil
}
func rgbaFrame(f govpx.Image) *image.RGBA {
	out := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	for y := 0; y < f.Height; y++ {
		for x := 0; x < f.Width; x++ {
			l := 298*(int(f.Y[y*f.YStride+x])-16) + 128
			u := int(f.U[y/2*f.UStride+x/2]) - 128
			v := int(f.V[y/2*f.VStride+x/2]) - 128
			i := y*out.Stride + x*4
			p := out.Pix[i : i+4]
			p[0] = byte(min(255, max(0, (l+409*v)>>8)))
			p[1] = byte(min(255, max(0, (l-100*u-208*v)>>8)))
			p[2] = byte(min(255, max(0, (l+516*u)>>8)))
			p[3] = 255
		}
	}
	return out
}
func newVideoEncoder(w, h, fps int) (*govpx.VP8Encoder, error) {
	return govpx.NewVP8Encoder(govpx.EncoderOptions{Width: w, Height: h, FPS: fps, RateControlMode: govpx.RateControlCBR, TargetBitrateKbps: videoKbps(w, h, fps), Deadline: govpx.DeadlineRealtime, CpuUsed: -8})
}
