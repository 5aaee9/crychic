// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"errors"
	"github.com/pion/webrtc/v4"

	"crychic/internal/mediacodec/pixel"
)

var vp8Capability = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP8, ClockRate: 90000, RTCPFeedback: []webrtc.RTCPFeedback{{Type: "nack"}, {Type: "nack", Parameter: "pli"}, {Type: "ccm", Parameter: "fir"}}}

type videoFrame struct {
	bgra pixel.BGRA
	nv12 pixel.NV12
}

func newBGRAFrame(pixels []byte, w, h, stride int) videoFrame {
	return videoFrame{bgra: pixel.BGRA{Pix: pixels, Width: w, Height: h, Stride: stride}}
}

func newNV12Frame(f pixel.NV12) videoFrame {
	return videoFrame{nv12: f}
}

func (f videoFrame) empty() bool  { return f.bgra.Pix == nil && f.nv12.Y == nil }
func (f videoFrame) isNV12() bool { return f.nv12.Y != nil }

func (f videoFrame) dims() (int, int) {
	if f.isNV12() {
		return f.nv12.Width, f.nv12.Height
	}
	return f.bgra.Width, f.bgra.Height
}

func (f videoFrame) size(maxEdge int) (int, int) {
	w, h := f.dims()
	return pixel.FitEven(w, h, maxEdge)
}

func (f videoFrame) validate() error {
	if f.isNV12() {
		nv := f.nv12
		cW, cH := (nv.Width+1)/2, (nv.Height+1)/2
		if nv.Width < 2 || nv.Height < 2 || nv.Width > 32768 || nv.Height > 32768 ||
			nv.YStride < nv.Width || len(nv.Y) < (nv.Height-1)*nv.YStride+nv.Width ||
			nv.UVStride < cW*2 || len(nv.UV) < (cH-1)*nv.UVStride+cW*2 {
			return errors.New("invalid NV12 capture")
		}
		return nil
	}
	b := f.bgra
	if b.Width < 2 || b.Height < 2 || b.Width > 32768 || b.Height > 32768 || b.Stride < 4*b.Width || b.Stride > len(b.Pix)/b.Height {
		return errors.New("invalid BGRA capture")
	}
	return nil
}
