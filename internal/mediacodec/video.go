// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mediacodec

import (
	"context"
	"image"
	"time"

	"github.com/nsgo-dev/nsgo-media/mediafile"
)

// VideoFrame is a still frame of a video, with the video's own size and
// length.
type VideoFrame struct {
	Image         *image.RGBA
	Width, Height int
	Duration      time.Duration
}

// ExtractVideoFrame decodes the first frame of the local video at path,
// fitted within maxEdge, through nsgo-media.
func ExtractVideoFrame(ctx context.Context, path string, maxEdge int) (VideoFrame, error) {
	if err := ctx.Err(); err != nil {
		return VideoFrame{}, err
	}
	type result struct {
		frame VideoFrame
		err   error
	}
	// mediafile takes no context, so a decode still running when ctx ends
	// finishes on its own.
	done := make(chan result, 1)
	go func() {
		frame, err := firstVideoFrame(path, maxEdge)
		done <- result{frame, err}
	}()
	select {
	case <-ctx.Done():
		return VideoFrame{}, ctx.Err()
	case r := <-done:
		return r.frame, r.err
	}
}

// firstVideoFrame decodes in software: opening a hardware decoder takes
// longer than decoding one frame saves.
func firstVideoFrame(path string, maxEdge int) (VideoFrame, error) {
	r, err := mediafile.OpenVideo(path, mediafile.ReadConfig{})
	if err != nil {
		return VideoFrame{}, err
	}
	defer r.Close()
	img, _, err := r.Frame(0)
	if err != nil {
		return VideoFrame{}, err
	}
	info := r.Info()
	return VideoFrame{Image: FitRGBA(img, maxEdge), Width: info.Width, Height: info.Height, Duration: info.Duration}, nil
}
