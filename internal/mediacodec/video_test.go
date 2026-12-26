// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
)

// writeTestVideo writes a 320×180 WebM at 10 frames a second, a frame of
// each color.
func writeTestVideo(t *testing.T, alpha bool, frames ...color.Color) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "clip.webm")
	w, err := mediafile.CreateVideo(path, mediafile.VideoConfig{Video: mediafile.VideoStream{
		Width: 320, Height: 180, RateNum: 10, Alpha: alpha, Encoder: "libvpx-vp9",
	}})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	for _, c := range frames {
		draw.Draw(img, img.Rect, image.NewUniform(c), image.Point{}, draw.Src)
		if err := w.WriteVideo(img); err != nil {
			_ = w.Abort()
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func nearColor(got, want color.RGBA) bool {
	near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 8 }
	return near(got.R, want.R) && near(got.G, want.G) && near(got.B, want.B) && near(got.A, want.A)
}

func TestExtractVideoFrameFitsTheFirstFrame(t *testing.T) {
	t.Parallel()
	red, blue := color.RGBA{R: 200, A: 255}, color.RGBA{B: 200, A: 255}
	path := writeTestVideo(t, false, red, blue, blue, blue, blue)
	for _, tt := range []struct{ maxEdge, w, h int }{{0, 320, 180}, {160, 160, 90}, {800, 320, 180}} {
		f, err := ExtractVideoFrame(context.Background(), path, tt.maxEdge)
		if err != nil {
			t.Fatal(err)
		}
		if f.Width != 320 || f.Height != 180 || f.Duration != 500*time.Millisecond {
			t.Errorf("maxEdge %d: video is %dx%d of %v, want 320x180 of 500ms", tt.maxEdge, f.Width, f.Height, f.Duration)
		}
		if b := f.Image.Bounds(); b.Dx() != tt.w || b.Dy() != tt.h {
			t.Errorf("maxEdge %d: frame is %v, want %dx%d", tt.maxEdge, b, tt.w, tt.h)
		}
		if got := f.Image.RGBAAt(tt.w/2, tt.h/2); !nearColor(got, red) {
			t.Errorf("maxEdge %d: frame shows %v, want the first frame's %v", tt.maxEdge, got, red)
		}
	}
}

func TestExtractVideoFrameKeepsAlpha(t *testing.T) {
	t.Parallel()
	half := color.RGBA{R: 100, A: 128}
	f, err := ExtractVideoFrame(context.Background(), writeTestVideo(t, true, half, half), 160)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Image.RGBAAt(80, 45); !nearColor(got, half) {
		t.Errorf("frame shows %v, want premultiplied %v", got, half)
	}
}

func TestExtractVideoFrameFails(t *testing.T) {
	t.Parallel()
	audio := filepath.Join(t.TempDir(), "voice.ogg")
	w, err := mediafile.CreateAudio(audio, mediafile.AudioConfig{SampleRate: 48000, Channels: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(w.WriteAudio(make([]float32, 48000)), w.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractVideoFrame(context.Background(), audio, 0); err == nil {
		t.Error("a file without video gave a frame")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ExtractVideoFrame(ctx, writeTestVideo(t, false, color.White), 0); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled context gave %v, want context.Canceled", err)
	}
}
