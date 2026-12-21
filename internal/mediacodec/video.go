// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"context"
	"image"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// VideoFrame is a still frame of a video, with the video's own size and
// length.
type VideoFrame struct {
	Image         *image.RGBA
	Width, Height int
	Duration      time.Duration
}

// ExtractVideoFrame decodes a frame of the local video at path, fitted
// within maxEdge, with the platform's own video decoders.
func ExtractVideoFrame(ctx context.Context, path string, maxEdge int) (VideoFrame, error) {
	f, err := core.ExtractVideoFrame(ctx, path, core.VideoFrameOptions{MaxEdge: maxEdge})
	if err != nil {
		return VideoFrame{}, err
	}
	return VideoFrame{Image: f.Image, Width: f.Width, Height: f.Height, Duration: f.Duration}, nil
}
