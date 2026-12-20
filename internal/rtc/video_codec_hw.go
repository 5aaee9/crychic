// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !(android && !cgo)

package rtc

import (
	"context"
	"errors"
	"image"
	"os"
	"runtime"
	"sync"

	hw "github.com/shibukawa/hwmediacodec"
	"golang.org/x/image/draw"
)

var hwVideoCodecs = [...]hw.Codec{
	videoAV1:  hw.AV1,
	videoH264: hw.H264,
	videoHEVC: hw.HEVC,
}

type hardwareEncoder struct {
	hw.Encoder
	codec     videoCodec
	ctx       context.Context
	w, h      int
	pts, step int64
	scaled    *image.RGBA
}

// v0.6.0 stops probing on NV_ENC_ERR_UNSUPPORTED_DEVICE. Exclude the
// unusable backend once, without overriding an explicit device policy.
var skipUnsupportedGPU sync.Once

func newHardwareEncoder(ctx context.Context, codec videoCodec, w, h, fps, kbps int) (*hardwareEncoder, error) {
	opts := []hw.EncoderOption{hw.WithInputFormat(hw.BGRA), hw.WithLowLatency(), hw.WithFrameRate(float64(fps)), hw.WithBitrate(kbps * 1000)}
	if codec == videoH264 {
		opts = append(opts, hw.WithProfile(hw.ProfileBaseline))
	}
	open := func() (hw.Encoder, error) { return hw.NewEncoder(ctx, hwVideoCodecs[codec], w, h, opts...) }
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
	return &hardwareEncoder{Encoder: enc, codec: codec, ctx: ctx, w: w, h: h, step: 90000 / int64(fps)}, nil
}

// v0.6.0 fixes the target at open. Swap only after the new session is ready
// so a device limit cannot interrupt an active track or its encryption state.
func (e *hardwareEncoder) setBitrate(fps, kbps int) error {
	next, err := newHardwareEncoder(e.ctx, e.codec, e.w, e.h, fps, kbps)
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

func newHardwareDecoder(ctx context.Context, codec videoCodec) (*hardwareDecoder, error) {
	d, err := hw.NewDecoder(ctx, hwVideoCodecs[codec], hw.WithOutputFormat(hw.RGBA), hw.WithDecodeOrder())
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
