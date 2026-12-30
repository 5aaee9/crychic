// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package rtc

import (
	"image"
	"strings"
	"sync"

	"github.com/pion/webrtc/v4"
)

type videoCodec uint32

const (
	videoAV1 videoCodec = iota
	videoHEVC
	videoH264
	videoVP9
	videoVP8
)

var videoFormats = [...]struct {
	codec      string
	capability webrtc.RTPCodecCapability
	payload    webrtc.PayloadType
}{
	videoAV1:  {"av1", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeAV1, ClockRate: 90000, RTCPFeedback: vp8Capability.RTCPFeedback}, 45},
	videoH264: {"h264", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH264, ClockRate: 90000, SDPFmtpLine: "level-asymmetry-allowed=1;packetization-mode=1;profile-level-id=42e01f", RTCPFeedback: vp8Capability.RTCPFeedback}, 102},
	videoHEVC: {"hevc", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeH265, ClockRate: 90000, RTCPFeedback: vp8Capability.RTCPFeedback}, 116},
	videoVP9:  {"vp9", webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeVP9, ClockRate: 90000, SDPFmtpLine: "profile-id=0", RTCPFeedback: vp8Capability.RTCPFeedback}, 98},
	videoVP8:  {"", vp8Capability, 96},
}

func parseVideoCodec(mime string) (videoCodec, bool) {
	for i, f := range videoFormats {
		if strings.EqualFold(f.capability.MimeType, mime) {
			return videoCodec(i), true
		}
	}
	return 0, false
}

func validVideoSize(w, h int) bool {
	return w >= 2 && h >= 2 && w <= 8192 && h <= 8192 && w*h <= 8192*4320
}
func videoKbps(w, h, fps int) int { return min(50000, max(300, w*h*fps/16000)) }

var decodableVideo = sync.OnceValue(func() [len(videoFormats)]bool {
	var ok [len(videoFormats)]bool

	for c := videoAV1; c <= videoVP8; c++ {
		d, err := newVideoDecoder(c)
		if err == nil {
			ok[c] = true
			d.Close()
		}
	}
	return ok
})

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
func (f videoFrame) preview() *image.RGBA {
	w, h := f.size(960)
	if f.isNV12() {
		return f.nv12.RGBA(max(1, w), max(1, h))
	}
	return f.bgra.RGBA(max(1, w), max(1, h))
}
