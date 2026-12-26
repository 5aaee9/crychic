// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	_ "image/gif"  // GIF for the Go fallback decoder
	_ "image/jpeg" // JPEG for the Go fallback decoder
	_ "image/png"  // PNG for the Go fallback decoder
	"io"
	"os"

	"github.com/nsgo-dev/nsgo/core"
	_ "golang.org/x/image/bmp"  // BMP for the Go fallback decoder
	_ "golang.org/x/image/webp" // WebP for the Go fallback decoder

	"crychic/internal/mediacodec/pixel"
)

// Probe reads a picture's upright size in pixels: the platform's native
// decoder first, then Go's decoders.
func Probe(ctx context.Context, data []byte) (int, int, error) {
	if w, h, err := core.ProbeImage(ctx, data); err == nil {
		return w, h, nil
	} else if ferr := nativeFailure(ctx, err); ferr != nil {
		return 0, 0, ferr
	}
	return probeGo(bytes.NewReader(data))
}

// ProbeFile reads the upright size in pixels of the picture at path: the
// platform's native decoder first, then Go's decoders.
func ProbeFile(ctx context.Context, path string) (int, int, error) {
	if w, h, err := core.ProbeImageFile(ctx, path); err == nil {
		return w, h, nil
	} else if ferr := nativeFailure(ctx, err); ferr != nil {
		return 0, 0, ferr
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	return probeGo(f)
}

// ProbeReader reads the size in pixels of the picture r holds with Go's
// decoders, for a picture with no path or bytes in hand.
func ProbeReader(r io.Reader) (int, int, error) {
	return probeGo(r)
}

// Decode decodes data to an upright premultiplied RGBA bitmap that fits
// within maxEdge (0 keeps the full size): the platform's native decoder
// first, then Go's decoders. A picture over MaxDecodePixels fails with
// ErrImageTooLarge before it decodes.
func Decode(ctx context.Context, data []byte, maxEdge int) (*image.RGBA, error) {
	d, err := core.DecodeImage(ctx, data, core.DecodeImageOptions{MaxEdge: maxEdge, MaxPixels: MaxDecodePixels})
	if err == nil && d.Image != nil {
		return d.Image, nil
	}
	if ferr := nativeFailure(ctx, err); ferr != nil {
		return nil, ferr
	}
	return decodeGo(data, maxEdge)
}

// DecodeFile decodes the picture at path as Decode does.
func DecodeFile(ctx context.Context, path string, maxEdge int) (*image.RGBA, error) {
	d, err := core.DecodeImageFile(ctx, path, core.DecodeImageOptions{MaxEdge: maxEdge, MaxPixels: MaxDecodePixels})
	if err == nil && d.Image != nil {
		return d.Image, nil
	}
	if ferr := nativeFailure(ctx, err); ferr != nil {
		return nil, ferr
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeGo(raw, maxEdge)
}

// nativeFailure returns the error a native decoder's failure ends the
// decode with, or nil when Go's decoders should try next.
func nativeFailure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, core.ErrImageTooLarge) {
		return ErrImageTooLarge
	}
	return nil
}

func probeGo(r io.Reader) (int, int, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}

func decodeGo(data []byte, maxEdge int) (*image.RGBA, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > MaxDecodePixels {
		return nil, ErrImageTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if img.Bounds().Empty() {
		return nil, errors.New("empty image bounds")
	}
	return fitRGBA(img, maxEdge), nil
}

// fitRGBA returns img as premultiplied RGBA, averaged down to fit within
// maxEdge (0 keeps the full size).
func fitRGBA(img image.Image, maxEdge int) *image.RGBA {
	rgba := toRGBA(img)
	w, h := rgba.Rect.Dx(), rgba.Rect.Dy()
	if maxEdge <= 0 || max(w, h) <= maxEdge {
		return rgba
	}
	if w >= h {
		return pixel.AreaScale(rgba, maxEdge, max(1, h*maxEdge/w))
	}
	return pixel.AreaScale(rgba, max(1, w*maxEdge/h), maxEdge)
}

func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, img, b.Min, draw.Src)
	return rgba
}
