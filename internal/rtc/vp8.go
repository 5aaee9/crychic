// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"github.com/pion/webrtc/v4"

	"crychic/internal/mediacodec/pixel"
)

var vp8Capability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}}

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

func (f bgraFrame) validate() error {
	if f.w < 2 || f.h < 2 || f.w > 32768 || f.h > 32768 || f.stride < 4*f.w || f.stride > len(f.pixels)/f.h {
		return errors.New("invalid BGRA capture")
	}
	return nil
}
