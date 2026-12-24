// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"fmt"
	"image"

	"github.com/nsgo-dev/nsgo-media/codec"

	"crychic/internal/mediacodec/pixel"
)

var codecNames = [...]string{
	videoVP8:  codec.VP8,
	videoVP9:  codec.VP9,
	videoAV1:  codec.AV1,
	videoH264: codec.H264,
	videoHEVC: codec.HEVC,
}

type videoEncoder struct {
	*codec.Encoder
	codec  videoCodec
	w, h   int
	scaled *image.RGBA
}

// newVideoEncoder opens an encoder of codec, on hardware for every codec
// but VP8, whose software encoder keeps up with a call.
func newVideoEncoder(c videoCodec, w, h, fps, kbps int) (*videoEncoder, error) {
	return openEncoder(c, w, h, fps, kbps, c != videoVP8)
}

func openEncoder(c videoCodec, w, h, fps, kbps int, hardwareOnly bool) (*videoEncoder, error) {
	enc, err := codec.NewEncoder(codec.EncoderConfig{Codec: codecNames[c], Width: w, Height: h, FPS: fps, BitRate: kbps * 1000})
	if err != nil {
		return nil, err
	}
	if hardwareOnly && !enc.Hardware() {
		_ = enc.Close()
		return nil, fmt.Errorf("no hardware %s encoder", codecNames[c])
	}
	return &videoEncoder{Encoder: enc, codec: c, w: w, h: h}, nil
}

// Backend names the encoder, for logs.
func (e *videoEncoder) Backend() string { return e.Name() }

func (e *videoEncoder) encode(f bgraFrame, key bool) ([]byte, error) {
	pixels, stride := f.pixels, f.stride
	if f.w != e.w || f.h != e.h {
		if e.scaled == nil {
			e.scaled = image.NewRGBA(image.Rect(0, 0, e.w, e.h))
		}
		f.bgra().ScaleNearest(pixel.BGRA{Pix: e.scaled.Pix, Width: e.w, Height: e.h, Stride: e.scaled.Stride})
		pixels, stride = e.scaled.Pix, e.scaled.Stride
	}
	au, err := e.Encode(codec.Frame{Format: codec.BGRA, Width: e.w, Height: e.h, Data: pixels, Stride: stride}, key)
	return au.Data, err
}

type videoDecoder struct {
	*codec.Decoder
}

func newVideoDecoder(c videoCodec) (*videoDecoder, error) {
	d, err := codec.NewDecoder(codec.DecoderConfig{Codec: codecNames[c]})
	if err != nil {
		return nil, err
	}
	return &videoDecoder{Decoder: d}, nil
}

// Backend says where the decoder decodes, for logs.
func (d *videoDecoder) Backend() string {
	if d.Hardware() {
		return "hardware"
	}
	return "software"
}

func (d *videoDecoder) decode(data []byte) (*image.RGBA, error) {
	img, err := d.Decode(data)
	if err != nil || img == nil {
		return nil, err
	}
	if !validVideoSize(img.Rect.Dx(), img.Rect.Dy()) {
		return nil, errors.New("invalid decoded dimensions")
	}
	return img, nil
}
