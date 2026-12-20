// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"context"
	"errors"
	"image"
	"os"
	"runtime"
	"sync"

	"github.com/pion/webrtc/v4"
	hw "github.com/shibukawa/hwmediacodec"
	"golang.org/x/image/draw"
)

var h264Capability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f", RTCPFeedback: vp8Capability.RTCPFeedback}

func validVideoSize(w, h int) bool {
	return w >= 2 && h >= 2 && w <= 8192 && h <= 8192 && w*h <= 8192*4320
}
func videoKbps(w, h, fps int) int { return min(50000, max(300, w*h*fps/16000)) }

var h264Available = sync.OnceValue(func() bool {
	d, err := newH264Decoder(context.Background())
	if err != nil {
		return false
	}
	d.Close()
	return true
})

type hardwareEncoder struct {
	hw.Encoder
	ctx       context.Context
	w, h      int
	pts, step int64
	scaled    *image.RGBA
}

// v0.6.0 stops probing on NV_ENC_ERR_UNSUPPORTED_DEVICE. Exclude the
// unusable backend once, without overriding an explicit device policy.
var skipUnsupportedGPU sync.Once

func newH264Encoder(ctx context.Context, w, h, fps, kbps int) (*hardwareEncoder, error) {
	open := func() (hw.Encoder, error) {
		return hw.NewEncoder(ctx, hw.H264, w, h, hw.WithInputFormat(hw.BGRA), hw.WithLowLatency(), hw.WithProfile(hw.ProfileBaseline), hw.WithFrameRate(float64(fps)), hw.WithBitrate(kbps*1000))
	}
	enc, err := open()
	var failure *hw.BackendError
	if errors.As(err, &failure) && failure.Backend == "nvidia" && failure.Op == "nvEncOpenEncodeSessionEx" && failure.Status == 2 {
		skipUnsupportedGPU.Do(func() {
			if _, ok := os.LookupEnv("HWMEDIACODEC_BACKENDS"); ok {
				return
			}
			switch runtime.GOOS {
			case "linux":
				os.Setenv("HWMEDIACODEC_BACKENDS", "vaapi,vpl")
			case "windows":
				os.Setenv("HWMEDIACODEC_BACKENDS", "mediafoundation")
			}
		})
		enc, err = open()
	}
	if err != nil {
		return nil, err
	}
	return &hardwareEncoder{Encoder: enc, ctx: ctx, w: w, h: h, step: 90000 / int64(fps)}, nil
}

// v0.6.0 fixes the target at open. Swap only after the new session is ready
// so a device limit cannot interrupt an active track or its encryption state.
func (e *hardwareEncoder) setBitrate(fps, kbps int) error {
	next, err := newH264Encoder(e.ctx, e.w, e.h, fps, kbps)
	if err != nil {
		return err
	}
	e.Close()
	e.Encoder = next.Encoder
	return nil
}
func (e *hardwareEncoder) encode(f bgraFrame, key bool) ([]byte, error) {
	pixels, stride := f.pixels, f.stride
	if f.w != e.w || f.h != e.h {
		if e.scaled == nil {
			e.scaled = image.NewRGBA(image.Rect(0, 0, e.w, e.h))
		}
		// Nearest-neighbor copies all four channels unchanged, including BGRA order.
		src := &image.RGBA{Pix: f.pixels, Stride: f.stride, Rect: image.Rect(0, 0, f.w, f.h)}
		draw.NearestNeighbor.Scale(e.scaled, e.scaled.Rect, src, src.Rect, draw.Src, nil)
		pixels, stride = e.scaled.Pix, e.scaled.Stride
	}
	frame := &hw.Frame{Width: e.w, Height: e.h, Format: hw.BGRA, Planes: [][]byte{pixels}, Strides: []int{stride}, PTS: e.pts, ForceKeyframe: key}
	if err := e.Send(e.ctx, frame); err != nil {
		return nil, err
	}
	e.pts += e.step
	p, err := e.Receive(e.ctx)
	if errors.Is(err, hw.ErrAgain) {
		return nil, nil
	}
	return p.Data, err
}

type hardwareDecoder struct {
	hw.Decoder
	ctx context.Context
	pts int64
}

func newH264Decoder(ctx context.Context) (*hardwareDecoder, error) {
	d, err := hw.NewDecoder(ctx, hw.H264, hw.WithOutputFormat(hw.RGBA), hw.WithDecodeOrder())
	if err != nil {
		return nil, err
	}
	return &hardwareDecoder{Decoder: d, ctx: ctx}, nil
}
func (d *hardwareDecoder) decode(data []byte) (*image.RGBA, error) {
	d.pts++
	if err := d.Send(d.ctx, hw.Packet{Data: data, PTS: d.pts}); err != nil {
		return nil, err
	}
	f, err := d.Receive(d.ctx)
	if errors.Is(err, hw.ErrAgain) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Release()
	if !validVideoSize(f.Width, f.Height) {
		return nil, errors.New("invalid decoded dimensions")
	}
	img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
	for y := range f.Height {
		copy(img.Pix[y*img.Stride:][:img.Stride], f.Planes[0][y*f.Strides[0]:])
	}
	return img, nil
}

func (v *videoCapture) nextVideoRate(current, ceiling int) int {
	report := v.loss.Swap(0)
	if report == 0 {
		return current
	}
	return adjustVideoRate(current, ceiling, report-1)
}

// RTCP reports loss in 256ths. Leave headroom after loss and recover gradually.
func adjustVideoRate(current, ceiling int, loss uint32) int {
	switch {
	case loss >= 26:
		return max(300, current*3/4)
	case loss <= 5:
		return min(ceiling, current+current/10)
	default:
		return current
	}
}
func (f bgraFrame) preview() *image.RGBA {
	w, h := f.size(960)
	w = max(1, w)
	h = max(1, h)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := f.pixels[y*f.h/h*f.stride:]
		dst := img.Pix[y*img.Stride:]
		for x := range w {
			i := x * f.w / w * 4
			j := x * 4
			dst[j], dst[j+1], dst[j+2], dst[j+3] = row[i+2], row[i+1], row[i], 255
		}
	}
	return img
}
